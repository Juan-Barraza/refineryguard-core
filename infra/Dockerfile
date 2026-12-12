FROM swaggerapi/swagger-ui:v5.36.0 AS swagger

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
COPY --from=swagger /usr/share/nginx/html/swagger-ui-bundle.js* /usr/share/nginx/html/swagger-ui.css* /app/swagger-ui/
USER appuser

EXPOSE 8080
ENTRYPOINT ["/app/refineryguard-api"]
