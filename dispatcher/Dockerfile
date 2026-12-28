# 第一段：编译 Go
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /dispatcher ./dispatcher

# 第二段：一个几乎空的箱子，只放编译好的 dispatcher
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /dispatcher /dispatcher
ENTRYPOINT ["/dispatcher"]
