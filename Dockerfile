FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /comic-pile . \
 && mkdir -p /cache && chown 65534:65534 /cache

FROM scratch
COPY --from=build /comic-pile /comic-pile
COPY --from=build --chown=65534:65534 /cache /cache
ENV COMIC_PILE_DIR=/comics COMIC_PILE_ADDR=:8080 COMIC_PILE_CACHE=/cache
EXPOSE 8080
USER 65534:65534
ENTRYPOINT ["/comic-pile"]
