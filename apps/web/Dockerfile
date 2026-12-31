FROM node:26.15.1-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
COPY vendor/ ./vendor/
RUN npm ci --no-audit --no-fund
COPY . .
ARG VITE_API_BASE_URL=/api
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
RUN npm run build \
    && find dist/assets -type f \( -name '*.js' -o -name '*.css' -o -name '*.svg' -o -name '*.json' \) -size +1k -exec gzip -9 -k -n {} +

FROM nginx:1.30.9-alpine
ENV WHIPPET_API_UPSTREAM=http://server:8080 \
    WHIPPET_API_CA_FILE=/etc/ssl/certs/ca-certificates.crt
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html
COPY LICENSE NOTICE /usr/share/licenses/whippet/
EXPOSE 80
