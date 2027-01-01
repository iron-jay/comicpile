FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.containerDir=/comics -X main.containerCache=/cache" -o /comic-pile . \
 && mkdir -p /comics /cache && chown 99:100 /cache

FROM scratch
COPY --from=build /comic-pile /comic-pile
COPY --from=build /comics /comics
COPY --from=build --chown=99:100 /cache /cache
# Starts as root only to take ownership of /cache, then switches to this user.
# 99:100 is Unraid's nobody:users. "docker run --user" also works.
ENV PUID=99 PGID=100
# Unraid's Apps tab reads the volumes and port to build its install form.
VOLUME ["/comics", "/cache"]
EXPOSE 8080
LABEL net.unraid.docker.webui="http://[IP]:[PORT:8080]/" \
      net.unraid.docker.icon="https://raw.githubusercontent.com/iron-jay/comicpile/main/unraid/icon.png"
ENTRYPOINT ["/comic-pile"]
