// Package iris serves a small, reproducible CPU inference model.
package iris

import (
	_ "embed"
	"encoding/json"
	"math"
)

const Name = "iris-v1"

var labels = [3]string{"setosa", "versicolor", "virginica"}

//go:embed model.json
var modelJSON []byte

var model = func() parameters {
	var p parameters
	if err := json.Unmarshal(modelJSON, &p); err != nil {
		panic(err)
	}
	return p
}()

type parameters struct {
	Mean   [4]float64    `json:"mean"`
	Scale  [4]float64    `json:"scale"`
	Weight [3][5]float64 `json:"weight"`
}

type Prediction struct {
	Class         string     `json:"class"`
	Probabilities [3]float64 `json:"probabilities"`
}

func Predict(features [4]float64) Prediction {
	probabilities := model.probabilities(model.standardize(features))
	return Prediction{Class: labels[argmax(probabilities)], Probabilities: probabilities}
}

func (p parameters) standardize(features [4]float64) [5]float64 {
	input := [5]float64{1}
	for i, feature := range features {
		input[i+1] = (feature - p.Mean[i]) / p.Scale[i]
	}
	return input
}

func (p parameters) probabilities(input [5]float64) [3]float64 {
	var scores [3]float64
	for i, weights := range p.Weight {
		for j, weight := range weights {
			scores[i] += weight * input[j]
		}
	}
	maximum := scores[argmax(scores)]
	var sum float64
	for i := range scores {
		scores[i] = math.Exp(scores[i] - maximum)
		sum += scores[i]
	}
	for i := range scores {
		scores[i] /= sum
	}
	return scores
}

func argmax(values [3]float64) int {
	best := 0
	for i := 1; i < len(values); i++ {
		if values[i] > values[best] {
			best = i
		}
	}
	return best
}
