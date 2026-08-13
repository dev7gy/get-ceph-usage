FROM golang:1.25 AS builder
WORKDIR /src
COPY go.mod main.go ./
RUN go mod tidy && CGO_ENABLED=0 go build -o /out/ceph-usage-loadtest .

FROM gcr.io/distroless/static-debian12
COPY --from=builder /out/ceph-usage-loadtest /usr/local/bin/ceph-usage-loadtest
ENTRYPOINT ["/usr/local/bin/ceph-usage-loadtest"]
