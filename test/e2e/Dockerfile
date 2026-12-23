# One image for both roles. The build context is prepared by run.sh.
FROM debian:stable-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends openssh-server openssh-client sudo curl git procps ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && ssh-keygen -A \
 && mkdir -p /run/sshd \
 && for u in owner dev; do useradd -m -s /bin/sh "$u" && usermod -p '*' "$u"; done \
 && echo 'dev ALL=(root) NOPASSWD: ALL' > /etc/sudoers.d/dev \
 && echo 'SetEnv BOXHERD_CLAUDE_INSTALL=/opt/install-claude.sh' >> /etc/ssh/sshd_config
COPY boxherd /usr/local/bin/boxherd
COPY fakeclaude.sh /opt/fakeclaude.sh
COPY install-claude.sh /opt/install-claude.sh
COPY systemctl /usr/local/bin/systemctl
RUN chmod 755 /usr/local/bin/boxherd /usr/local/bin/systemctl /opt/install-claude.sh /opt/fakeclaude.sh
CMD ["sleep", "infinity"]
