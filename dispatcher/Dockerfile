# build the Go program
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /dispatcher ./dispatcher

# run it in an almost empty image
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /dispatcher /dispatcher
ENTRYPOINT ["/dispatcher"]
