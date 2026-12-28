FROM debian:trixie-slim AS build
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates clang curl git libc6-dev
ARG TARGETARCH
RUN set -eu; \
    case "$TARGETARCH" in \
        amd64) arch=x86_64; hash=22bc7b4896607dfc0d69dab91db54416b94367b81646e77d12054f682866ec9a ;; \
        arm64) arch=arm64; hash=d91624e00ac7560d213b17b6e0e44bd147710971a15a4fbd6985bf6efb506d7e ;; \
        *) exit 1 ;; \
    esac; \
    curl -fsSL "https://github.com/anomalyco/blood/releases/download/v0.0.23/blood-0.0.23-linux-$arch.tar.gz" -o compiler.tar.gz; \
    echo "$hash  compiler.tar.gz" | sha256sum -c -; \
    mkdir /opt/blood /out; \
    tar xzf compiler.tar.gz -C /opt/blood; \
    ln -s "$(find /opt/blood -name blood -type f | head -1)" /usr/local/bin/blood
WORKDIR /src
COPY package.blood package.lock ./
RUN blood pkg fetch
COPY *.blood package.sh ./
RUN sh package.sh /out

FROM scratch
COPY --from=build /out/edge.tar.gz /
