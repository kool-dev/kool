FROM golang:1.26.11 AS build

ARG BUILD_VERSION=0.0.0-auto

WORKDIR /app

COPY . /app

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /tmp/listener ./services/proxy/listener \
	&& gzip -nc /tmp/listener > services/proxy/listener.gz \
	&& go build -a \
	-tags 'osusergo netgo static_build' \
	-ldflags '-X kool-dev/kool/commands.version='$BUILD_VERSION' -extldflags "-static"' \
	-o kool

FROM docker:29-cli

ENV DOCKER_HOST=tcp://docker:2375

COPY --from=build /app/kool /usr/local/bin/kool

RUN apk add --no-cache git bash \
	&& apk upgrade --no-cache zlib \
	&& rm -rf /var/cache/apk/* /tmp/*

CMD [ "kool" ]
