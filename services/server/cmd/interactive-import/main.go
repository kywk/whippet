// Command interactive-import provisions external identities and workspace policies.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/whippet/whippet/services/server/internal/identity"
)

func main() {
	os.Exit(run(os.Args[1:], os.Getenv("DATABASE_URL"), os.Stdin, os.Stdout))
}

func run(args []string, dsn string, input io.Reader, out io.Writer) int {
	flags := flag.NewFlagSet("interactive-import", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	actor := flags.String("actor", "", "平台管理員 ID")
	apply := flags.Bool("apply", false, "寫入變更")
	err := flags.Parse(args)
	if err != nil || flags.NArg() != 0 || !validText(*actor) || dsn == "" {
		fmt.Fprintln(out, "用法：設定 DATABASE_URL，執行 interactive-import --actor 管理員ID [--apply] < batch.json（預設 dry-run）")
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	batch, err := readBatch(input)
	if err != nil {
		fmt.Fprintln(out, err)
		return 2
	}
	profiles, err := identity.LoadProfiles(os.Getenv("WHIPPET_INTERACTIVE_PROFILES"))
	if err != nil || len(profiles) == 0 {
		fmt.Fprintln(out, "請檢查 WHIPPET_INTERACTIVE_PROFILES 設定檔")
		return 2
	}
	if err := batch.checkProfiles(profiles); err != nil {
		fmt.Fprintln(out, err)
		return 2
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		fmt.Fprintln(out, "資料庫設定錯誤")
		return 1
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := importBatch(ctx, db, *actor, batch, *apply); err != nil {
		fmt.Fprintln(out, err)
		return 1
	}
	mode := "dry-run"
	if *apply {
		mode = "applied"
	}
	fmt.Fprintf(out, "%s identities=%d policies=%d\n", mode, len(batch.Identities), len(batch.Policies))
	return 0
}
