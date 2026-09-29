FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /rssinfosec .

FROM gcr.io/distroless/static-debian12
WORKDIR /app
COPY --from=build /rssinfosec /app/rssinfosec
COPY allinfosecnews_sources.opml /app/allinfosecnews_sources.opml
COPY job_sources.json /app/job_sources.json
COPY templates /app/templates
COPY static /app/static
VOLUME ["/data"]
ENV DB_PATH=/data/rssinfosec.db
EXPOSE 8080
ENTRYPOINT ["/app/rssinfosec"]
