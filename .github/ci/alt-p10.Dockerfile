# Образ для CI на раннерах ALT: alt:p10 с уже установленными пакетами,
# чтобы задачи не ставили их через apt при каждом запуске.
# Нужен для сборки под Alt Linux 10.4: CGO + GTK3 + WebKit2GTK (Wails v2).
# Go ставит actions/setup-go в кэш инструментов раннера.
#
# Тег образа — хэш этого файла и текущего месяца: задача «CI-образ» в ci.yml
# собирает и публикует образ, только если образа с таким тегом ещё нет. Поэтому
# образ обновляется раз в месяц и при правке файла, а ветка с изменённым образом
# не ломает CI в main и других ветках.
FROM alt:p10

RUN apt-get update -qq \
 && apt-get install -y -qq \
      git tar gzip ca-certificates \
      gcc pkg-config \
      libgtk+3-devel libwebkit2gtk-devel \
 && apt-get clean \
 && rm -rf /var/lib/apt/lists/*

LABEL org.opencontainers.image.source="https://github.com/Hidden-Den/depersonalization-service" \
      org.opencontainers.image.description="ALT p10 + gcc, GTK3, WebKit2GTK для CI Деперсонализации ПД"
