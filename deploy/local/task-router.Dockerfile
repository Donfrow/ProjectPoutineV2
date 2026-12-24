FROM scratch
COPY --chmod=0555 taskrouter /taskrouter
USER 65532:65532
ENTRYPOINT ["/taskrouter"]
