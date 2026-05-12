# Hermes Agent Container
#
# IMPORTANT: You must copy the pre-built Hermes binary into this build context
# before building the image:
#
#   cp /usr/local/bin/hermes ./hermes-linux-amd64
#   docker build -t hermes-agent .
#
# The binary is not included in the repository — obtain from the Hermes release page.

FROM debian:bookworm-slim

# Install minimal runtime dependencies
RUN apt-get update && apt-get install -y \
    ca-certificates \
    tzdata \
    curl \
    && rm -rf /var/lib/apt/lists/*

# Copy pre-built Hermes binary (must exist in build context)
# The binary should be named hermes-linux-amd64 in the build context
COPY hermes-linux-amd64 /usr/local/bin/hermes
RUN chmod +x /usr/local/bin/hermes

# Copy startup entrypoint
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

# Hermes config directory
RUN mkdir -p /root/.hermes

EXPOSE 8642

# Default environment — override via K8s Deployment env vars
ENV HERMES_API_KEY=test123 \
    HERMES_PORT=8642 \
    HERMES_LOG_LEVEL=info

ENTRYPOINT ["/entrypoint.sh"]
