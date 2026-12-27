FROM node:22-alpine AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --ignore-scripts
COPY . .
# Public values, built into the website. Never pass a secret here.
ARG VITE_HF_OAUTH_CLIENT_ID=
ARG VITE_ANONYMOUS_UPLOAD_URL=
RUN VITE_BASE_PATH=/ VITE_BACKEND=true npm run build

FROM nginx:stable-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /src/dist /usr/share/nginx/html
HEALTHCHECK --interval=10s --timeout=5s --retries=3 CMD ["wget", "-qO", "/dev/null", "http://127.0.0.1/"]
