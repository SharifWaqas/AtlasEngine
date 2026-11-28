FROM golang:1.27-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/atlas .

FROM alpine:3.23 AS runtime
RUN apk add --no-cache ca-certificates \
    && adduser -D atlas \
    && mkdir /data \
    && chown atlas:atlas /data
COPY --from=build /out/atlas /usr/local/bin/atlas
USER atlas
ENV BIND_HOST=0.0.0.0 ATLAS_STATE=/data/jobs.json
EXPOSE 8080
ENTRYPOINT ["atlas"]

FROM runtime AS aws
ADD --chmod=0444 https://truststore.pki.rds.amazonaws.com/global/global-bundle.pem /etc/ssl/rds-global-bundle.pem

FROM runtime AS local
