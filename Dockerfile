FROM golang:1.27.5-alpine AS bau
WORKDIR /quelle
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=entwicklung
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /mailr .

FROM alpine:3.24
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 mailr \
 && mkdir -m 700 /daten && chown mailr /daten
ENV TZ=Europe/Berlin MAILR_DATEN=/daten
USER mailr
COPY --from=bau /mailr /usr/local/bin/mailr
EXPOSE 8460
VOLUME /daten
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8460/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/mailr"]
