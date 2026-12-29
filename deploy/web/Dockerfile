# The web app, as a deployment runs it. Built from the repository's root:
#   docker build -f deploy/web/Dockerfile -t zentik-web .
#
# Nothing about the deployment is read while building: every setting is
# read when the server starts, so one image serves any deployment.
ARG NODE_IMAGE=node:22-alpine@sha256:83d923b3c7447fd998cbada9d918d67f64efc7375a104f4ce681f0e8cd496400

FROM ${NODE_IMAGE} AS build
WORKDIR /src/web
ENV NEXT_TELEMETRY_DISABLED=1
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npx next build && npm prune --omit=dev --no-audit --no-fund && rm -rf .next/cache

FROM ${NODE_IMAGE}
WORKDIR /app
ENV NODE_ENV=production NEXT_TELEMETRY_DISABLED=1
COPY --from=build /src/web/package.json /src/web/next.config.ts ./
COPY --from=build /src/web/node_modules ./node_modules
COPY --from=build --chown=node:node /src/web/.next ./.next
USER node
EXPOSE 3000
CMD ["node", "node_modules/next/dist/bin/next", "start", "-H", "0.0.0.0", "-p", "3000"]
