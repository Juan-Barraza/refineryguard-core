FROM golang:1.26-alpine AS builder
WORKDIR /app

COPY go.* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /refineryguard-api ./cmd/api

FROM alpine:3.20
RUN addgroup -S appgroup && adduser -S appuser -G appgroup
WORKDIR /app

COPY --from=builder /refineryguard-api /app/refineryguard-api
USER appuser

EXPOSE 8080
ENTRYPOINT ["/app/refineryguard-api"]
