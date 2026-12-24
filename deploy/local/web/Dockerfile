FROM scratch
COPY --chmod=0555 gateway /server
COPY --chmod=0555 portal /portal
USER 65532:65532
ENTRYPOINT ["/server"]
