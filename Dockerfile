FROM golang:1.24-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
COPY vendor/ vendor/
COPY . .
RUN go build -mod=vendor -o pantry .

FROM alpine:latest
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /app/pantry .
COPY static/ static/
COPY data/ data/
EXPOSE 8080
VOLUME ["/app/data"]
CMD ["./pantry"]
