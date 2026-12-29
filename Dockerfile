FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY go.mod main.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/http-relay .

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 relay
COPY --from=builder /out/http-relay /usr/local/bin/http-relay
USER relay
EXPOSE 18080
ENTRYPOINT ["/usr/local/bin/http-relay"]
CMD ["-addr", "0.0.0.0:18080"]
