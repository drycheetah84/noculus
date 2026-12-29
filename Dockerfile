# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/meta-server ./cmd/meta-server

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/meta-server /usr/local/bin/meta-server
VOLUME ["/app/data", "/app/pki"]
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/meta-server"]
