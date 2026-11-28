package main

import (
	"encoding/json"
	"fmt"
	"math"

	"atlasengine/internal/iris"
)

func executeIris(payload string) (string, error) {
	var input struct {
		Model    string       `json:"model"`
		Features [][]*float64 `json:"features"`
	}
	if err := json.Unmarshal([]byte(payload), &input); err != nil {
		return "", fmt.Errorf("invalid model request: %w", err)
	}
	if input.Model != iris.Name || len(input.Features) == 0 || len(input.Features) > 64 {
		return "", fmt.Errorf("expected model %q and 1 to 64 feature rows", iris.Name)
	}
	predictions := make([]iris.Prediction, len(input.Features))
	for i, row := range input.Features {
		var features [4]float64
		if len(row) != len(features) {
			return "", fmt.Errorf("row %d must contain four measurements", i)
		}
		for j, value := range row {
			if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) || *value <= 0 || *value > 100 {
				return "", fmt.Errorf("row %d measurement %d must be in (0, 100] cm", i, j)
			}
			features[j] = *value
		}
		predictions[i] = iris.Predict(features)
	}
	out, err := json.Marshal(struct {
		Model       string            `json:"model"`
		Predictions []iris.Prediction `json:"predictions"`
	}{Model: iris.Name, Predictions: predictions})
	return string(out), err
}
