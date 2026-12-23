# A throwaway Linux client for trying Boxherd on one computer. The build
# context is prepared by ../docker-client.sh. Not for real use.
FROM debian:stable-slim
ARG SSH_PORT=2222
RUN apt-get update \
 && apt-get install -y --no-install-recommends openssh-server sudo curl git procps ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && ssh-keygen -A \
 && mkdir -p /run/sshd \
 && useradd -m -s /bin/bash dev && usermod -p '*' dev \
 && echo 'dev ALL=(root) NOPASSWD: ALL' > /etc/sudoers.d/dev \
 && echo "Port $SSH_PORT" >> /etc/ssh/sshd_config
COPY boxherd /usr/local/bin/boxherd
COPY systemctl /usr/local/bin/systemctl
RUN chmod 755 /usr/local/bin/boxherd /usr/local/bin/systemctl
CMD ["sleep", "infinity"]
