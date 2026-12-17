FROM node:22-alpine AS build
WORKDIR /src
COPY . .
RUN npm ci && npm run build

FROM nginx:1.27-alpine
COPY --from=build /src/apps/web-pc/dist /usr/share/nginx/html
COPY nginx.conf /etc/nginx/conf.d/default.conf
