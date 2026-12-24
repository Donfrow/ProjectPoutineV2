FROM docker.io/library/debian:trixie-slim@sha256:ab3b3c8c5159eebfca4376430132d53c4d425f869c765ecbe47177a030da575d AS debian

# This is the only build stage with network access. The pinned base supplies
# Debian's archive configuration and signing keys.
FROM debian AS packages
RUN set -eux; \
    mkdir -p /offline/build/partial /offline/runtime/partial; \
    apt-get update; \
    apt-get -o Dir::Cache::archives=/offline/build install -y --download-only --no-install-recommends \
      autoconf automake build-essential libtool libtool-bin pkg-config yasm \
      libcurl4-openssl-dev libedit-dev libjpeg-dev libminiupnpc-dev libnatpmp-dev libpcre2-dev \
      libspeex-dev libspeexdsp-dev libsqlite3-dev libssl-dev libtiff-dev uuid-dev zlib1g-dev; \
    apt-get -o Dir::Cache::archives=/offline/runtime install -y --download-only --no-install-recommends \
      libcurl4t64 libedit2 libgcc-s1 libjpeg62-turbo libminiupnpc18 libnatpmp1t64 libpcre2-8-0 \
      libspeex1 libspeexdsp1 libsqlite3-0 libssl3t64 libstdc++6 libtiff6 libuuid1 zlib1g

FROM debian AS builder
RUN --network=none --mount=type=bind,from=packages,source=/offline/build,target=/offline,ro \
    set -eu; dpkg --unpack /offline/*.deb; dpkg --configure --pending

ARG BUILD_JOBS=4
ENV PKG_CONFIG_PATH=/opt/freeswitch/lib/pkgconfig \
    LD_LIBRARY_PATH=/opt/freeswitch/lib
WORKDIR /build
COPY sofia-sip.tar.gz spandsp.tar.gz freeswitch.tar.gz modules.conf /build/
RUN --network=none set -eux; \
    for archive in sofia-sip spandsp freeswitch; do \
      mkdir "$archive"; \
      tar -xzf "$archive.tar.gz" -C "$archive" --strip-components=1; \
    done; \
    cd /build/sofia-sip; \
    autoreconf -fi; \
    ./configure --prefix=/opt/freeswitch --disable-static; \
    make -j "$BUILD_JOBS"; \
    make install
RUN --network=none set -eux; \
    cd /build/spandsp; \
    autoreconf -fi; \
    ./configure --prefix=/opt/freeswitch --disable-static; \
    make -j "$BUILD_JOBS"; \
    make install
RUN --network=none set -eux; \
    cd /build/freeswitch; \
    cp /build/modules.conf modules.conf; \
    ./bootstrap.sh -j; \
    ./configure --prefix=/opt/freeswitch --disable-fhs --disable-libvpx --disable-libyuv --disable-debug; \
    make -j "$BUILD_JOBS"; \
    make install; \
    install -d /runtime/bin /runtime/lib /runtime/mod; \
    install -m 0755 /opt/freeswitch/bin/freeswitch /opt/freeswitch/bin/fs_cli /runtime/bin/; \
    cp -a /opt/freeswitch/lib/libfreeswitch.so* /opt/freeswitch/lib/libsofia-sip-ua.so* /opt/freeswitch/lib/libspandsp.so* /runtime/lib/; \
    while IFS= read -r path; do \
      module="${path##*/}"; \
      install -m 0755 "/opt/freeswitch/mod/$module.so" /runtime/mod/; \
    done < /build/modules.conf

FROM debian AS runtime
RUN --network=none --mount=type=bind,from=packages,source=/offline/runtime,target=/offline,ro \
    set -eu; dpkg --unpack /offline/*.deb; dpkg --configure --pending
COPY --from=builder /runtime/ /opt/freeswitch/
ENV LD_LIBRARY_PATH=/opt/freeswitch/lib
RUN --network=none set -eu; \
    for artifact in /opt/freeswitch/bin/* /opt/freeswitch/mod/*.so; do \
      dependencies="$(ldd "$artifact")"; \
      printf '%s\n' "$dependencies"; \
      if printf '%s\n' "$dependencies" | grep -q 'not found'; then exit 1; fi; \
    done; \
    test ! -e /opt/freeswitch/mod/mod_signalwire.so; \
    test ! -e /opt/freeswitch/conf; \
    /opt/freeswitch/bin/freeswitch -version

COPY --chmod=0555 voicewatch /opt/freeswitch/bin/voicewatch
COPY --chmod=0444 resolved.PCMU /opt/freeswitch/resolved.PCMU
COPY --chmod=0555 browsermedia /opt/freeswitch/bin/browsermedia
WORKDIR /opt/freeswitch
USER 65532:65532
ENTRYPOINT ["/opt/freeswitch/bin/freeswitch"]
CMD ["-c", "-nonat", "-nonatmap"]
