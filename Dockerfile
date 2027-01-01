FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.containerDir=/comics -X main.containerCache=/cache -X main.containerUID=99 -X main.containerGID=100" -o /comic-pile . \
 && mkdir -p /comics /cache && chown 99:100 /cache

FROM scratch
COPY --from=build /comic-pile /comic-pile
COPY --from=build /comics /comics
COPY --from=build --chown=99:100 /cache /cache
# Starts as root only to take ownership of /cache, then switches to this user.
# The user is 99:100 (Unraid's nobody:users) unless PUID and PGID are set.
# "docker run --user" also works. Defaults are built into the binary, not ENV
# lines, because Unraid's Apps tab shows every ENV line as an unnamed field.
# Unraid's Apps tab reads the volumes and port to build its install form.
VOLUME ["/comics", "/cache"]
EXPOSE 8080
LABEL net.unraid.docker.webui="http://[IP]:[PORT:8080]/" \
      net.unraid.docker.icon="https://raw.githubusercontent.com/iron-jay/comicpile/main/unraid/icon.png"
ENTRYPOINT ["/comic-pile"]
