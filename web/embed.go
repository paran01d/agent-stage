package web

import "embed"

//go:embed index.html share.html assets/*
var FS embed.FS
