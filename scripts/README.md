For the Entware routers

Скопируйте туда бинарник и скрипт pacat-alsa.sh, затем:

sh
opkg update && opkg install alsa-utils
cp pacat-alsa.sh /opt/bin/pacat
cp pacat-alsa.sh /opt/bin/parec
chmod +x /opt/bin/pacat /opt/bin/parec

3. Какие устройства указать

sh
arecord -l    # микрофоны
aplay -l      # динамики
cat /proc/asound/cards

Если в квадратных скобках у карты написано, например, Device, то:

sh
export SIP_PASS='пароль'
./sipcli4hid -server 192.168.1.10 -user 1001 -hid \
  -mic plughw:CARD=Device,DEV=0 \
  -speaker plughw:CARD=Device,DEV=0

plughw сам преобразует частоту и число каналов, если карта не поддерживает 8/16 кГц моно. Имя карты надёжнее номера (plughw:1,0), который может измениться после перезагрузки.

Звук лучше сначала проверить отдельно:

sh
arecord -D plughw:CARD=Device,DEV=0 -f S16_LE -r 16000 -c 1 -d 5 /tmp/t.wav
aplay -D plughw:CARD=Device,DEV=0 /tmp/t.wav

Что ещё учесть

Для USB-гарнитуры нужны не только звуковые модули (snd-usb-audio), но и hidraw. Проверьте, что появляется /dev/hidraw0, иначе кнопки работать не будут. Правила udev при запуске от root не нужны.
-virtual-device с этой заменой не работает, потому что ему нужен pactl.
Для -radio дополнительно нужен ffmpeg.

Если нужен именно PulseAudio, в Entware есть pulseaudio-daemon и pulseaudio-tools. Тогда скрипт не нужен, а имена устройств берите из pactl list short sources и pactl list short sinks. Но на слабом роутере я бы начал с ALSA: меньше нагрузка и нет отдельного демона.

Скрипт я проверил с заглушками вместо aplay и arecord, на реальном роутере он не запускался. Если звук будет заикаться, увеличьте в нём --buffer-time до 160000.