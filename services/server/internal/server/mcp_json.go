package server

import "github.com/whippet/whippet/services/server/internal/core"

func strictJSONNoDuplicates(raw []byte) error { return core.StrictJSONNoDuplicates(raw) }
