FROM scratch
LABEL projectpoutine.version="v2"
COPY --chmod=0555 setup /setup
USER 65532:65532
ENTRYPOINT ["/setup"]
