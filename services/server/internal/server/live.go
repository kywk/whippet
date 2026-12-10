package server

import "github.com/whippet/whippet/services/server/internal/run"

const (
	LiveLease         = run.LiveLease
	MaxLiveFrameBytes = run.MaxLiveFrameBytes
	MaxLiveSDPBytes   = run.MaxLiveSDPBytes
)

type (
	ICEServer      = run.ICEServer
	LiveTarget     = run.LiveTarget
	LiveCommand    = run.LiveCommand
	LiveStore      = run.LiveStore
	LiveController = run.LiveController
	LiveMessage    = run.LiveMessage
	LiveError      = run.LiveError
	LiveEndpoint   = run.LiveEndpoint
	LiveFrame      = run.LiveFrame
	LiveSession    = run.LiveSession
	LiveHub        = run.LiveHub
)

var (
	NewLiveHub      = run.NewLiveHub
	ParseICEServers = run.ParseICEServers
)
