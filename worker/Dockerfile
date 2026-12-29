# build the Go program
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /worker ./worker

# run it on top of the simulator image (docker build -t match-sim ../match_sim)
FROM match-sim
COPY --from=build /worker /worker
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
ENV SIM_DIR=/app/headless
ENTRYPOINT ["/worker"]
