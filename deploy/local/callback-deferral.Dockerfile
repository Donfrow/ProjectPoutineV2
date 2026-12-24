FROM scratch
COPY --chmod=0555 callbackdeferral /callbackdeferral
USER 65546:65532
ENTRYPOINT ["/callbackdeferral"]
