# Only for GoReleaser, which puts the binaries of a release here (dockers_v2 in .goreleaser.yaml).
# This base has certificates for the downloads from GitHub, and a user without rights.
FROM gcr.io/distroless/static-debian13:nonroot
ARG TARGETPLATFORM
COPY LICENSE build/THIRD_PARTY_LICENSES.txt /usr/share/doc/lumicore/
COPY $TARGETPLATFORM/lumicore /usr/bin/lumicore
ENTRYPOINT ["/usr/bin/lumicore"]
