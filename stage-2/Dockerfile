# Build stage: the Go toolchain compiles one static binary. The service uses only the Go
# standard library, so the build fetches nothing but this base image.
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY engine ./engine
COPY api ./api
COPY main.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /dispatch .

# Run stage: just the binary. The journal lives in /data, on the container's own
# filesystem, so it survives a restart of the container (even a SIGKILL).
FROM scratch
COPY --from=build /dispatch /dispatch
ENV PORT=8080 DATA_DIR=/data
EXPOSE 8080
ENTRYPOINT ["/dispatch"]
