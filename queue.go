package main

import (
	"context"
	"errors"
	"time"
)

const leaseDuration = 5 * time.Second

var (
	ErrNotFound    = errors.New("not found")
	ErrConflict    = errors.New("key conflict")
	ErrStaleLease  = errors.New("stale lease")
	ErrInvalidText = errors.New("invalid PostgreSQL text or key length")
)

type FinishRequest struct {
	Token, Result string
	Failed        bool
}

type QueueStats struct {
	States   map[string]int
	Attempts int
	Workers  int
}

func emptyStats() QueueStats {
	return QueueStats{States: map[string]int{"queued": 0, "running": 0, "done": 0, "dead": 0}}
}

type Queue interface {
	Submit(context.Context, Job) (Job, bool, error)
	Get(context.Context, string) (Job, error)
	Claim(context.Context, Capability) (Job, error)
	Finish(context.Context, string, FinishRequest) (Job, error)
	Renew(context.Context, string, string) (Job, error)
	Stats(context.Context) (QueueStats, error)
	Ready(context.Context) error
}

func sameSubmission(a, b Job) bool {
	return a.Key == b.Key && a.Payload == b.Payload && a.Priority == b.Priority &&
		a.Kind == b.Kind && a.MemoryMB == b.MemoryMB
}

func priorityBefore(a, b Job) bool {
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	if !a.Created.Equal(b.Created) {
		return a.Created.Before(b.Created)
	}
	return a.ID < b.ID
}
