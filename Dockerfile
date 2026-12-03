# Build
FROM golang:1.26-bookworm AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY main.go ./
COPY internal ./internal

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/river-job-runner .

# Runtime
FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app

COPY --from=build /out/river-job-runner /usr/local/bin/river-job-runner

# The server reads openapi.yaml from its working directory at startup.
COPY openapi.yaml ./openapi.yaml

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/river-job-runner"]
