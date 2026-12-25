FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build

ARG TARGETOS TARGETARCH VERSION=dev

WORKDIR /src

COPY . .

RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/glovebox ./cmd/glovebox \
    && mkdir /out/data

FROM scratch

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /src/LICENSE /LICENSE
COPY --from=build /out/glovebox /glovebox
COPY --from=build --chown=65532:65532 /out/data /data

USER 65532:65532

VOLUME /data

EXPOSE 7461

ENTRYPOINT ["/glovebox"]

# Without a password the server refuses to start on this address.
CMD ["server", "-addr", "0.0.0.0:7461", "-dir", "/data", "-allow-plaintext"]
