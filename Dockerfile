FROM golang:1.25.5-alpine3.23 as build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY . .
RUN go build -v -o /app/exporter ./...

FROM alpine:3.23.0 as run
WORKDIR /app
COPY --from=build /app/exporter /app/exporter
ENTRYPOINT /app/exporter