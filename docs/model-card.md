# Iris inference model

AtlasEngine routes `kind: inference` jobs to workers that advertise inference or no kind restriction. The CPU worker serves the original fixed binary classifier for three-element JSON arrays and the versioned `iris-v1` classifier for object payloads.

## Interface

Send `{"model":"iris-v1","features":[[5.1,3.5,1.4,0.2]]}` as the job's payload string. Each request can contain 1–64 rows. Row columns are sepal length, sepal width, petal length, and petal width in centimeters. Measurements must be finite and in (0, 100]. Predictions include the class label and probabilities in this order: setosa, versicolor, virginica.

## Provenance and evaluation

Multinomial logistic regression uses a softmax output and L2-regularized batch gradient descent. The trainer uses 120 rows and holds out every fifth row in the corrected, class-ordered dataset, yielding ten held-out samples per class. Standardization uses training statistics. The embedded weights are deterministic and the test refits and checks them against the artifact.

Run `go test ./internal/iris -run TestTrainIris -count=1 -v`. To regenerate intentionally, set `ATLAS_REFIT_IRIS=1` for that command, then unset it and rerun the test.

The recorded held-out result was **29/30 correct (96.7%)**. Iris is a small teaching dataset. The model illustrates model versioning, deterministic inference, batch contracts, and reproducibility. Treat its predictions as a demo.

Fisher, R. (1936). Iris. [UCI Machine Learning Repository, DOI 10.24432/C56C76](https://doi.org/10.24432/C56C76), [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The checked-in CSV is the corrected version from [scikit-learn 1.6.1](https://github.com/scikit-learn/scikit-learn/blob/1.6.1/sklearn/datasets/data/iris.csv).
