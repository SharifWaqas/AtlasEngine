package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// A tiny fixed logistic regression model demonstrates actual inference, not training.
func execute(j Job) (string, error) {
	switch j.Kind {
	case "", "hash":
		sum := sha256.Sum256([]byte(j.Payload))
		return hex.EncodeToString(sum[:]), nil
	case "inference":
		if strings.HasPrefix(strings.TrimSpace(j.Payload), "{") {
			return executeIris(j.Payload)
		}
		var features []float64
		if err := json.Unmarshal([]byte(j.Payload), &features); err != nil || len(features) != 3 {
			return "", fmt.Errorf("expected three numeric features")
		}
		score := -0.4 + 0.8*features[0] - 0.3*features[1] + 0.6*features[2]
		probability := 1 / (1 + math.Exp(-score))
		b, err := json.Marshal(map[string]any{"probability": probability, "class": probability >= 0.5})
		return string(b), err
	default:
		return "", fmt.Errorf("unknown workload")
	}
}

type Capability struct {
	WorkerID string `json:"worker_id,omitempty"`
	MemoryMB int    `json:"memory_mb"`
	Kind     string `json:"kind"`
}

func eligible(j Job, c Capability) bool {
	return (c.MemoryMB == 0 || j.MemoryMB <= c.MemoryMB) && (c.Kind == "" || j.Kind == c.Kind || (j.Kind == "" && c.Kind == "hash"))
}
