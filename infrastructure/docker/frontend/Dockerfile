# Courtroom UI dev server for docker compose (roadmap F08). Build from the repo root.
FROM node:22-alpine
WORKDIR /app
RUN chown node:node /app
USER node
COPY --chown=node:node frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY --chown=node:node frontend/ ./
EXPOSE 15173
CMD ["npm", "run", "dev"]
