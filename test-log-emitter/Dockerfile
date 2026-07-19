FROM alpine:3.20

COPY entrypoint.sh /usr/local/bin/log-emitter
RUN chmod +x /usr/local/bin/log-emitter

ENV LOG_PATH=/logs

ENTRYPOINT ["/usr/local/bin/log-emitter"]
