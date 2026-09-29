FROM golang:1.26 AS build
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
