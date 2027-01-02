# The compiler runs on the machine that builds, and writes a program for the one that will run it.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags=-s -o /vitalsink ./cmd/vitalsink
# Most libraries ask that their licence comes with every copy.
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/vitalsink | sort -u | \
    while read -r path dir; do \
        mkdir -p "/licenses/$path" && find "$dir" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' \) -exec cp {} "/licenses/$path/" \; ; \
        [ -n "$(ls "/licenses/$path")" ] || echo "This version comes without a licence file, see https://$path" > "/licenses/$path/NOTE"; \
    done && mkdir /licenses/go && cp /usr/local/go/LICENSE /licenses/go/ && cp LICENSE internal/web/static/inter-OFL.txt internal/web/static/*-LICENSE.txt /licenses/

# A new volume takes over the owner of the directory that it covers.
RUN mkdir -p /empty/imports

# Has CA certificates and time zones, but no shell. Its tags carry no version, the digest pins it.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL org.opencontainers.image.source=https://github.com/Heliopsy/vitalsink \
    org.opencontainers.image.description="Your health data from every device, on your own server" \
    org.opencontainers.image.licenses=AGPL-3.0-only
COPY --from=build /licenses /licenses
COPY --from=build --chown=65532:65532 /empty/imports /var/lib/vitalsink/imports
COPY --from=build /vitalsink /usr/local/bin/vitalsink
ENTRYPOINT ["/usr/local/bin/vitalsink"]
