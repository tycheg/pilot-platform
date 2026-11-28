# syntax=docker/dockerfile:1
# Taxi platform image: the taxi engine built from its manifest
# (engine/components.yaml) by reasonr-build from the released framework
# modules, and the UI build of pilot-ui (build context `ui`: its web/
# directory at the pinned version, make deps). The model is not in the
# image: it is mounted as a volume. The build context is the platform
# directory (engine*.yaml at its root); make images runs:
#
#   docker build --build-context ui=.deps/pilot-ui/web -f src/Dockerfile -t taxi-engine:0.1.0 .
#   cd ../pilot-model && reasonr test && reasonr dev   # the model on this image (reasonr.yaml)
FROM scratch AS ui

FROM golang:1.27.4 AS build
ARG REASONR_BUILD=v0.1.2
RUN go install github.com/tycheg/reasonr-engine/cmd/reasonr-build@${REASONR_BUILD}
WORKDIR /src/engine
COPY src/engine/ ./
RUN CGO_ENABLED=0 reasonr-build -f components.yaml -o /taxi-engine

FROM node:26.13.1 AS uibuild
WORKDIR /ui
COPY --from=ui / ./
RUN rm -rf node_modules dist && npm ci && npm run build

FROM gcr.io/distroless/static-debian13
COPY --from=build /taxi-engine /taxi-engine
COPY --from=uibuild /ui/dist /ui
COPY engine.yaml /etc/taxi/
# Model debug environment: reasonr dev takes it from the image.
COPY compose.dev.yaml /etc/reasonr/dev/compose.yaml
COPY engine.dev.yaml /etc/reasonr/dev/engine.yaml
EXPOSE 8080
ENTRYPOINT ["/taxi-engine"]
