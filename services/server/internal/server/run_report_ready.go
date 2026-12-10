package server

import "database/sql"

func (p *Postgres) reportReady(key sql.NullString, size sql.NullInt64) bool {
	if p.Artifacts == nil || !key.Valid || !size.Valid || size.Int64 <= 0 {
		return false
	}
	f, err := p.Artifacts.Open(key.String)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	return err == nil && info.Mode().IsRegular() && info.Size() == size.Int64
}
