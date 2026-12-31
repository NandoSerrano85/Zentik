# Keycloak, set up for Zentik, as a deployment runs it: production mode, a
# PostgreSQL database, behind a proxy that ends https. Built from the
# repository's root:
#   docker build -f deploy/keycloak/Dockerfile -t zentik-keycloak .
#
# The image is the one Keycloak's makers publish, with the realm file,
# Zentik's look for its pages and a start script that refuses to start on
# settings that would leave sign-in open or broken.
ARG KEYCLOAK_IMAGE=keycloak/keycloak:26.8.4@sha256:d6fa62cdbf02f731d58ecc23d26dc90d3696a7bd839d6452189ad19b454bb165

FROM ${KEYCLOAK_IMAGE} AS build
ENV KC_DB=postgres KC_HEALTH_ENABLED=true
RUN /opt/keycloak/bin/kc.sh build

FROM ${KEYCLOAK_IMAGE}
COPY --from=build /opt/keycloak/ /opt/keycloak/
COPY deploy/keycloak/zentik-realm.json /opt/keycloak/data/import/zentik-realm.json
# How Keycloak's pages look and read, so that sign-in is one experience with
# Zentik. The realm file names it.
COPY deploy/keycloak/theme/zentik /opt/keycloak/themes/zentik
COPY deploy/keycloak/check-settings.sh /opt/keycloak/bin/zentik-check-settings.sh
COPY deploy/keycloak/start.sh /opt/keycloak/bin/zentik-start.sh
# Plain http inside, because the proxy in front ends https. Keycloak is
# told to believe that proxy's X-Forwarded headers, as its makers say to
# behind one; here that decides whose address it records for a sign-in.
ENV KC_DB=postgres KC_HEALTH_ENABLED=true KC_HTTP_ENABLED=true KC_HTTP_PORT=8080 KC_PROXY_HEADERS=xforwarded
EXPOSE 8080
ENTRYPOINT ["/opt/keycloak/bin/zentik-start.sh"]
