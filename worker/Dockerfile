# 第一段：编译 Go
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /worker ./worker

# 第二段：在模拟器的箱子上，加上编译好的 worker
FROM match-sim
COPY --from=build /worker /worker
ENV SIM_DIR=/app/headless
ENTRYPOINT ["/worker"]
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt