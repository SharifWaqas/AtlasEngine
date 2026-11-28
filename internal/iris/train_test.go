package iris

import (
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

//go:embed testdata/iris.csv
var sourceData string

type sample struct {
	features [4]float64
	label    int
}

func split(t *testing.T) (training, holdout []sample) {
	t.Helper()
	reader := csv.NewReader(strings.NewReader(sourceData))
	reader.FieldsPerRecord = 5
	rows, err := reader.ReadAll()
	if err != nil || len(rows) != 151 {
		t.Fatalf("Iris CSV: records=%d error=%v", len(rows), err)
	}
	for i, row := range rows[1:] {
		var item sample
		for j := range item.features {
			item.features[j], err = strconv.ParseFloat(row[j], 64)
			if err != nil {
				t.Fatal(err)
			}
		}
		item.label, err = strconv.Atoi(row[4])
		if err != nil || item.label < 0 || item.label >= len(labels) {
			t.Fatalf("invalid class %q", row[4])
		}
		if i%5 == 0 {
			holdout = append(holdout, item)
		} else {
			training = append(training, item)
		}
	}
	return training, holdout
}

func train(samples []sample) parameters {
	const epochs, learningRate, regularization = 1000, 0.2, 0.002
	n := float64(len(samples))
	var p parameters
	for _, sample := range samples {
		for j, feature := range sample.features {
			p.Mean[j] += feature / n
		}
	}
	for _, sample := range samples {
		for j, feature := range sample.features {
			centered := feature - p.Mean[j]
			p.Scale[j] += centered * centered / n
		}
	}
	for j := range p.Scale {
		p.Scale[j] = math.Sqrt(p.Scale[j])
	}
	for range epochs {
		var gradient [3][5]float64
		for _, sample := range samples {
			input := p.standardize(sample.features)
			probability := p.probabilities(input)
			probability[sample.label]--
			for class, residual := range probability {
				for j, value := range input {
					gradient[class][j] += residual * value
				}
			}
		}
		for class, row := range gradient {
			for j, grad := range row {
				p.Weight[class][j] -= learningRate * (grad/n + regularization*p.Weight[class][j])
			}
		}
	}
	return p
}

func TestTrainIris(t *testing.T) {
	training, holdout := split(t)
	fitted := train(training)
	if os.Getenv("ATLAS_REFIT_IRIS") == "1" {
		data, err := json.MarshalIndent(fitted, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("model.json", append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	} else {
		for j := range fitted.Mean {
			if math.Abs(fitted.Mean[j]-model.Mean[j]) > 1e-10 || math.Abs(fitted.Scale[j]-model.Scale[j]) > 1e-10 {
				t.Fatalf("standardization changed at feature %d", j)
			}
		}
		for i, row := range fitted.Weight {
			for j, weight := range row {
				if math.Abs(weight-model.Weight[i][j]) > 1e-10 {
					t.Fatalf("weight changed at %d/%d", i, j)
				}
			}
		}
	}
	var correct int
	for _, sample := range holdout {
		if argmax(fitted.probabilities(fitted.standardize(sample.features))) == sample.label {
			correct++
		}
	}
	t.Logf("Iris v1: trained on %d rows, held-out accuracy %d/%d (%.1f%%)", len(training), correct, len(holdout), 100*float64(correct)/float64(len(holdout)))
	if correct < 24 {
		t.Fatal("held-out model quality regressed")
	}
}
