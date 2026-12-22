// Command corgi-reconcile is for database operators only. See the Corgi runbook.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"time"

	_ "github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

func main() {
	var r corgi.Reconciliation
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || os.Getenv("DATABASE_URL") == "" {
		fmt.Fprintln(os.Stderr, "需要 DATABASE_URL 與一筆 JSON 對帳紀錄")
		os.Exit(2)
	}
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = corgi.Reconcile(ctx, db, r)
		cancel()
		db.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "未確認對帳成功，請核對資料庫、派工識別、查證階段及稽核紀錄")
		os.Exit(1)
	}
	fmt.Println("已記錄", r.Action)
}
