#!/usr/bin/env bash
# Tests, builds and deploys the dispatcher and the worker.
# Run it from this folder, with the simulator repo next to it as match_sim.
set -euo pipefail

REGISTRY=us-central1-docker.pkg.dev/arcc-batch/arcc

go vet ./...
go test ./...

docker build -t match-sim ../match_sim
docker build -f dispatcher/Dockerfile -t $REGISTRY/dispatcher .
docker build -f worker/Dockerfile -t $REGISTRY/worker .

docker push $REGISTRY/dispatcher
docker push $REGISTRY/worker

gcloud run deploy dispatcher --image $REGISTRY/dispatcher
gcloud run jobs update worker --image $REGISTRY/worker