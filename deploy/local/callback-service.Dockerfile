FROM scratch
COPY --chmod=0555 callbackservice /callbackservice
USER 65548:65532
ENTRYPOINT ["/callbackservice"]
