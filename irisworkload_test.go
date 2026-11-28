package main

import (
	"encoding/json"
	"math"
	"testing"
)

func TestIrisWorkload(t *testing.T) {
	result, err := execute(Job{Kind: "inference", Payload: `{"model":"iris-v1","features":[[5.1,3.5,1.4,0.2],[6.9,3.1,5.4,2.1]]}`})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Model       string
		Predictions []struct {
			Class         string
			Probabilities [3]float64
		}
	}
	if err := json.Unmarshal([]byte(result), &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "iris-v1" || len(got.Predictions) != 2 ||
		got.Predictions[0].Class != "setosa" || got.Predictions[1].Class != "virginica" {
		t.Fatal(result)
	}
	for _, p := range got.Predictions {
		if math.Abs(p.Probabilities[0]+p.Probabilities[1]+p.Probabilities[2]-1) > 1e-12 {
			t.Fatal(p)
		}
	}
	for _, payload := range []string{
		`{"model":"unknown","features":[[1,2,3,4]]}`,
		`{"model":"iris-v1","features":[[1,2,3]]}`,
		`{"model":"iris-v1","features":[[1,2,3,null]]}`,
	} {
		if _, err := execute(Job{Kind: "inference", Payload: payload}); err == nil {
			t.Fatalf("accepted %s", payload)
		}
	}
}
