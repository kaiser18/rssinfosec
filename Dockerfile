FROM golang:1.26@sha256:6c2a5538f964f1c82f97ad14988bf05de100d922d159d0e398b54c7b0ca0c6c9 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o /rssinfosec ./cmd/rssinfosec
RUN mkdir /data && chown 65532:65532 /data

FROM scratch
WORKDIR /app
COPY --from=build /rssinfosec /app/rssinfosec
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=65532:65532 /data /data
COPY config /app/config
COPY web /app/web
VOLUME ["/data"]
ENV DB_PATH=/data/rssinfosec.db
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/app/rssinfosec"]
