FROM scratch
COPY blood_mqtt /blood_mqtt
COPY docker-libs/lib64/ /lib64/
EXPOSE 1883 8883 8083 9090
ENTRYPOINT ["/blood_mqtt"]
