FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /shelf . \
 && mkdir -p /cache && chown 65534:65534 /cache

FROM scratch
COPY --from=build /shelf /shelf
COPY --from=build --chown=65534:65534 /cache /cache
ENV SHELF_DIR=/comics SHELF_ADDR=:8080 SHELF_CACHE=/cache
EXPOSE 8080
USER 65534:65534
ENTRYPOINT ["/shelf"]
