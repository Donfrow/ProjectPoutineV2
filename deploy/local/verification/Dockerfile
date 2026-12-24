FROM node:24.24.0-alpine AS node
FROM postgres:16-alpine AS worker
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY deploy/local/verification/worker.cjs /worker.cjs
USER 65532:65532
ENTRYPOINT ["node","/worker.cjs"]

FROM projectpoutine-v2/voice:ppv2-333-reviewed-base AS engine
COPY --from=node /usr/local/bin/node /node
COPY --from=node /lib/ld-musl-x86_64.so.1 /musl/
COPY --from=node /usr/lib/libstdc++.so.6* /usr/lib/libgcc_s.so.1 /musl/
COPY deploy/voice/voice.yaml /app/deploy/voice/voice.yaml
COPY deploy/local/ConsoleSwitch.cjs /app/deploy/local/ConsoleSwitch.cjs
USER 65532:65532
ENTRYPOINT ["/musl/ld-musl-x86_64.so.1","--library-path","/musl","/node","/app/deploy/local/ConsoleSwitch.cjs"]
CMD ["--serve"]

FROM engine AS validation
COPY cmd/platform/testdata/dialpatterns.json /app/cmd/platform/testdata/dialpatterns.json
CMD ["--self-test"]
