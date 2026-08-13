FROM golang:1.25 AS builder
WORKDIR /src
COPY go.mod main.go ./
RUN go mod tidy && CGO_ENABLED=0 go build -o /out/ceph-usage-exporter .

FROM gcr.io/distroless/static-debian12
COPY --from=builder /out/ceph-usage-exporter /usr/local/bin/ceph-usage-exporter
EXPOSE 9090
ENTRYPOINT ["/usr/local/bin/ceph-usage-exporter"]
