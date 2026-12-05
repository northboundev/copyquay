# Instalar Copyquay

Esta guía te lleva de cero a tener un portapapeles compartido entre tus ordenadores y tus móviles. Se tarda unos 15 minutos.

[Read in English](install.md)

## Índice

1. [Cómo encajan las piezas](#1-cómo-encajan-las-piezas)
2. [Antes de empezar](#2-antes-de-empezar)
3. [Prepara tu tailnet](#3-prepara-tu-tailnet)
4. [Consigue el programa](#4-consigue-el-programa)
5. [Arranca el servidor](#5-arranca-el-servidor)
6. [Deja el servidor siempre en marcha](#6-deja-el-servidor-siempre-en-marcha)
7. [Conecta tus ordenadores](#7-conecta-tus-ordenadores)
8. [Instala la app en el móvil o la tablet](#8-instala-la-app-en-el-móvil-o-la-tablet)
9. [Limita quién puede usarlo](#9-limita-quién-puede-usarlo)
10. [Uso diario](#10-uso-diario)
11. [Actualizar](#11-actualizar)
12. [Problemas frecuentes](#12-problemas-frecuentes)
13. [Desinstalar](#13-desinstalar)

> **Antes de empezar: contraseñas.** El agente omite el contenido marcado como sensible cuando el escritorio expone esa marca y excluye los gestores de contraseñas habituales cuando puede identificar la aplicación activa. Una contraseña copiada sin esas protecciones puede llegar al historial y a tus otros ordenadores. Usa mejor el autorrelleno del gestor.

## 1. Cómo encajan las piezas

Copyquay es un solo programa, `copyquay`, que funciona de dos formas.

| Pieza | Comando | Dónde se ejecuta | Qué hace |
| --- | --- | --- | --- |
| Servidor | `copyquay serve` | Un equipo siempre encendido: un servidor de casa, una Raspberry Pi o un ordenador que no se apaga | Guarda el historial compartido y sirve la app web |
| Agente | `copyquay agent` | Cada ordenador con macOS, Windows o Linux | Envía al servidor lo que copias y te pone en el portapapeles lo que copian los demás, sin que hagas nada |
| App web | Abre la dirección del servidor | iPhone, iPad, Android o cualquier navegador | Muestra el historial. Copias cualquier recorte con un toque o envías lo que tienes |

El servidor entra en tu tailnet como un dispositivo más, llamado `copyquay` por defecto. No es accesible desde internet y no hay cuentas ni servicios en la nube.

## 2. Antes de empezar

Necesitas:

- Una cuenta de [Tailscale](https://tailscale.com). Basta con el plan Personal gratuito.
- Tailscale instalado y con la sesión iniciada en cada dispositivo que quieras usar, todos en la misma tailnet.
- Permisos de administrador en esa tailnet, para el paso 3.
- Un equipo que esté siempre encendido para el servidor. Puede ser macOS, Linux o Windows, en amd64 o arm64.

En los ordenadores con Linux que vayan a usar el agente, instala también una herramienta de portapapeles:

```sh
# Wayland (la mayoría de escritorios recientes)
sudo apt install wl-clipboard
# X11
sudo apt install xclip
```

Si tu distribución no usa apt, usa su gestor de paquetes.

## 3. Prepara tu tailnet

La app web necesita HTTPS, porque los navegadores solo dejan usar el portapapeles en páginas seguras. Tailscale da los certificados gratis.

1. Abre la [página DNS](https://login.tailscale.com/admin/dns) de la consola de administración de Tailscale.
2. En **MagicDNS**, pulsa **Enable MagicDNS** si está desactivado.
3. En **HTTPS Certificates**, pulsa **Enable HTTPS**.

Tu tailnet tiene ahora un nombre como `tail1234.ts.net`, que aparece en esa misma página. El servidor estará en `https://copyquay.tail1234.ts.net`.

> Los certificados HTTPS se publican en un registro público de transparencia, así que el nombre `copyquay.tail1234.ts.net` pasa a ser público. El servidor en sí sigue siendo accesible solo desde tu tailnet.

## 4. Consigue el programa

### Opción A: descarga una versión publicada

1. Abre la [página de versiones](https://github.com/northboundev/Copyquay/releases/latest).
2. Descarga el archivo de cada equipo:

   | Sistema | Archivo |
   | --- | --- |
   | Mac con Apple silicon (M1 o posterior) | `copyquay-darwin-arm64` |
   | Mac con Intel | `copyquay-darwin-amd64` |
   | Linux, PC de 64 bits | `copyquay-linux-amd64` |
   | Linux en Raspberry Pi 4/5 u otro ARM | `copyquay-linux-arm64` |
   | Windows | `copyquay-windows-amd64.exe` |

3. Comprueba el archivo con `SHA256SUMS`, de la misma versión. No te lo saltes: demuestra que la descarga no se ha alterado. El comando tiene que mostrar `OK` junto a tu archivo:

   ```sh
   sha256sum -c SHA256SUMS --ignore-missing   # Linux
   shasum -a 256 -c SHA256SUMS --ignore-missing   # macOS
   ```

4. Cámbiale el nombre a `copyquay` (`copyquay.exe` en Windows) y déjalo en un sitio fijo.

   En macOS y Linux:

   ```sh
   mkdir -p ~/.local/bin
   mv ~/Downloads/copyquay-* ~/.local/bin/copyquay
   chmod +x ~/.local/bin/copyquay
   ```

   En macOS el programa no está firmado, así que Gatekeeper lo bloquea la primera vez. Quítale la marca de descarga una sola vez:

   ```sh
   xattr -d com.apple.quarantine ~/.local/bin/copyquay
   ```

   En Windows, crea `C:\Users\<tu usuario>\Copyquay\` y mueve ahí `copyquay.exe`.

5. Comprueba que funciona:

   ```sh
   ~/.local/bin/copyquay version
   ```

### Opción B: compílalo tú

Instala [Go](https://go.dev/dl/) 1.27.4 o posterior y después:

```sh
git clone https://github.com/northboundev/Copyquay.git
cd Copyquay
CGO_ENABLED=0 go build -trimpath -tags ts_omit_logtail,ts_omit_peerapiserver -ldflags "-s -w" -o copyquay ./cmd/copyquay
```

Las dos etiquetas desactivan el envío de registros de diagnóstico a Tailscale y su servicio *peer API*, que Copyquay no necesita. Las versiones publicadas se compilan igual. En Windows, usa `-o copyquay.exe`. Para compilar para otro sistema, define `GOOS` y `GOARCH`, por ejemplo `GOOS=darwin GOARCH=arm64`.

## 5. Arranca el servidor

En el equipo que está siempre encendido:

```sh
~/.local/bin/copyquay serve
```

1. La primera vez muestra un enlace de inicio de sesión de Tailscale que empieza por `https://login.tailscale.com/`. Ábrelo en cualquier navegador y aprueba el nuevo dispositivo.
2. Cuando está listo, muestra la dirección del servidor, por ejemplo `https://copyquay.tail1234.ts.net`. Apúntala: la usarás en todos los dispositivos.
3. Abre esa dirección en el navegador de un dispositivo de tu tailnet. Deberías ver la app de Copyquay con el historial vacío.

La primera visita puede tardar unos segundos mientras Tailscale emite el certificado.

El servidor guarda su identidad de Tailscale en una carpeta `copyquay` dentro de tu carpeta de configuración de usuario, así que no te vuelve a pedir que inicies sesión. El historial solo lo guarda en memoria: al reiniciar el servidor se borra, también lo fijado.

Opciones útiles:

| Opción | Por defecto | Para qué sirve |
| --- | --- | --- |
| `--hostname` | `copyquay` | Nombre del dispositivo en tu tailnet y primera parte de la dirección |
| `--state-dir` | Carpeta de configuración + `/copyquay` | Dónde se guarda la identidad de Tailscale |
| `--max-clips` | `50` | Recortes sin fijar que se conservan |
| `--ttl` | `24h` | Cuánto duran los recortes sin fijar |
| `--max-image` | `10485760` | Tamaño máximo de imagen en bytes (10 MiB) |
| `--max-bytes` | `268435456` | Memoria total para el historial, fijados incluidos, en bytes (256 MiB) |
| `--allow` | ninguno | Limita el acceso, mira el [paso 9](#9-limita-quién-puede-usarlo) |
| `--allow-tailnet` | desactivado | Acepta a todos los dispositivos que permita tu tailnet, no solo los tuyos |

Para instalarlo sin intervención, crea una [clave de autenticación](https://login.tailscale.com/admin/settings/keys) de un solo uso y con caducidad corta, y pásala sin que quede en el historial de la terminal:

```sh
read -rs TS_AUTHKEY && export TS_AUTHKEY   # pega la clave y pulsa Intro
~/.local/bin/copyquay serve
unset TS_AUTHKEY
```

La clave solo hace falta la primera vez. No la guardes en scripts ni en archivos de servicio.

## 6. Deja el servidor siempre en marcha

Para el servidor del paso 5 con Ctrl+C y configúralo para que arranque solo.

### Linux (systemd)

1. Crea `~/.config/systemd/user/copyquay.service`:

   ```ini
   [Unit]
   Description=Copyquay hub
   After=network-online.target

   [Service]
   ExecStart=%h/.local/bin/copyquay serve
   Restart=on-failure
   RestartSec=5
   NoNewPrivileges=yes
   PrivateTmp=yes

   [Install]
   WantedBy=default.target
   ```

2. Actívalo y deja que funcione sin una sesión abierta:

   ```sh
   systemctl --user daemon-reload
   systemctl --user enable --now copyquay
   sudo loginctl enable-linger "$USER"
   ```

3. El servicio usa la misma carpeta de estado que el paso 5, así que inicia sesión solo. Si alguna vez vuelve a pedirlo, busca el enlace en el registro:

   ```sh
   journalctl --user -u copyquay -f
   ```

### macOS (launchd)

Crea `~/Library/LaunchAgents/dev.copyquay.hub.plist` y cambia `TU_USUARIO` por tu usuario de macOS:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.copyquay.hub</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/TU_USUARIO/.local/bin/copyquay</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/Users/TU_USUARIO/Library/Logs/copyquay-hub.log</string>
</dict>
</plist>
```

Cárgalo con `launchctl load ~/Library/LaunchAgents/dev.copyquay.hub.plist`. El registro queda en `~/Library/Logs/copyquay-hub.log`.

### Windows

Ejecuta esto una vez en PowerShell, cambiando la ruta si dejaste el archivo en otro sitio. No hace falta una ventana de administrador:

```powershell
$action = New-ScheduledTaskAction -Execute "$env:USERPROFILE\Copyquay\copyquay.exe" -Argument "serve"
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName "Copyquay hub" -Action $action -Trigger $trigger -Settings $settings
```

## 7. Conecta tus ordenadores

Hazlo en cada ordenador con macOS, Windows o Linux que quieras sincronizar automáticamente. Tailscale tiene que estar en marcha y con la sesión iniciada en la misma tailnet.

1. Consigue el programa como en el [paso 4](#4-consigue-el-programa).
2. Arranca el agente con la dirección del paso 5:

   ```sh
   ~/.local/bin/copyquay agent --hub https://copyquay.tail1234.ts.net
   ```

3. Copia un texto. Aparece arriba del todo en la app web en un segundo o dos. Copia algo en otro dispositivo y ya lo puedes pegar aquí.

El agente sincroniza texto e imágenes PNG o JPEG. Cuando una aplicación ofrece a la vez texto y una imagen, como hacen las hojas de cálculo, los procesadores de texto y los gestores de archivos, el agente envía el texto. Solo envía la imagen si no hay texto o si el texto es únicamente la dirección web o el nombre de archivo de la imagen. Escribe las imágenes recibidas como PNG en el portapapeles y convierte a PNG los mapas de bits nativos de macOS y Windows. Las imágenes pueden tener hasta 40 megapíxeles y 16.384 píxeles por lado. El agente admite hasta 10 MiB por imagen y un servidor configurado con un límite inferior puede rechazar el envío. Las imágenes WebP enviadas desde la app web se quedan en el historial, pero el agente no las pega.

- **macOS y Windows** usan el portapapeles del sistema y no requieren herramientas adicionales.
- **Linux** necesita `wl-clipboard` en Wayland o `xclip` en X11 para las imágenes. X11 también necesita `xprop` para identificar la aplicación activa, que suele venir en el paquete `x11-utils` en Debian y Ubuntu.

El agente nunca envía el contenido que la aplicación de origen marca como sensible: los tipos ocultos o transitorios del portapapeles en macOS, las exclusiones del historial y del portapapeles en la nube en Windows, y la marca de gestor de contraseñas de KDE en Linux. Por defecto, también omite lo copiado mientras está activo un gestor de contraseñas habitual como 1Password, Bitwarden, KeePass, KeePassXC, Dashlane, Proton Pass, Acceso a Llaveros o Enpass. Comprueba la aplicación activa en cada sondeo y alrededor de cada lectura, así que también omite lo copiado justo antes de cambiar de aplicación. No puede detectar una aplicación que copia sin estar activa. Añade `--ignore-app NOMBRE` para excluir otras aplicaciones. Puedes repetirlo o pasar una lista separada por comas, por ejemplo, `--ignore-app "Notas Privadas,ExampleVault"`. Se compara sin distinguir mayúsculas y minúsculas con el nombre o identificador de la app en macOS, con el nombre del ejecutable en Windows o con `WM_CLASS` en X11. Usa `--no-default-ignores` para desactivar la lista integrada. Las exclusiones por aplicación no están disponibles en Wayland, que no le dice al agente qué aplicación está activa.

Un recorte remoto nunca sustituye lo que copiaste después de que llegara. Para distinguir una copia nueva de un portapapeles sin cambios, el agente usa el contador de cambios del sistema en macOS y Windows, y la marca de tiempo de la selección que informa `xclip` en X11. Wayland, `xsel` y las aplicaciones de X11 que no informan de esa marca no ofrecen ningún contador. Ahí, volver a copiar el mismo contenido sensible o excluido, o copiar archivos sin texto, parece que no cambia nada, así que un recorte entrante que ya se estaba descargando puede sustituirlo. Cópialo de nuevo cuando llegue el recorte. Por la misma razón, el contenido que el agente no envió, como una contraseña, no se envía si vacías el portapapeles y lo vuelves a copiar desde otra aplicación.

Cuando el servidor pausa la sincronización, el agente deja de enviar los cambios locales y de aplicar los recortes recibidos hasta que el servidor indica que la pausa ha terminado, ya sea por su conexión en directo o cuando el agente vuelve a preguntar a la hora prevista. El reloj del propio ordenador nunca termina una pausa. Lo copiado durante la pausa se queda en este equipo, porque al reanudar el agente toma el portapapeles actual como punto de partida. Lo mismo ocurre cuando el agente pierde la conexión con el servidor: lo que copies mientras está desconectado, y cualquier cambio que siguiera pendiente de envío al cortarse la conexión, no se envía al reconectar. Cópialo de nuevo para enviarlo. Al reconectar, el agente sí pega el recorte más reciente del servidor si aún no lo había recibido. Un envío fallido se reintenta durante aproximadamente medio minuto y después se descarta.

Para sincronizar en un solo sentido, añade `--send-only` (este ordenador envía pero nunca recibe) o `--receive-only` (recibe pero nunca envía).

### Arrancar el agente al iniciar sesión

**macOS:** crea `~/Library/LaunchAgents/dev.copyquay.agent.plist`, cambiando `TU_USUARIO` y la dirección del servidor:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.copyquay.agent</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/TU_USUARIO/.local/bin/copyquay</string>
    <string>agent</string>
    <string>--hub</string>
    <string>https://copyquay.tail1234.ts.net</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/Users/TU_USUARIO/Library/Logs/copyquay-agent.log</string>
</dict>
</plist>
```

Después ejecuta `launchctl load ~/Library/LaunchAgents/dev.copyquay.agent.plist`.

**Linux:** el agente necesita tu sesión de escritorio para llegar al portapapeles. Crea `~/.config/systemd/user/copyquay-agent.service`:

```ini
[Unit]
Description=Copyquay agent
PartOf=graphical-session.target
After=graphical-session.target

[Service]
ExecStart=%h/.local/bin/copyquay agent --hub https://copyquay.tail1234.ts.net
Restart=on-failure
RestartSec=5

[Install]
WantedBy=graphical-session.target
```

Después ejecuta `systemctl --user enable --now copyquay-agent`.

**Windows:** en PowerShell, con la dirección de tu servidor:

```powershell
$action = New-ScheduledTaskAction -Execute "$env:USERPROFILE\Copyquay\copyquay.exe" -Argument "agent --hub https://copyquay.tail1234.ts.net"
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName "Copyquay agent" -Action $action -Trigger $trigger -Settings $settings
```

## 8. Instala la app en el móvil o la tablet

En los móviles no se usa el agente. En su lugar, instalas la app web en la pantalla de inicio y funciona como una app normal.

### iPhone y iPad

1. Abre la app de Tailscale y comprueba que está conectada.
2. Abre la dirección del servidor en **Safari**.
3. Toca el botón **Compartir**, luego **Añadir a pantalla de inicio** y luego **Añadir**.
4. Abre Copyquay desde la pantalla de inicio.

Para enviar lo que has copiado en el iPhone, toca **Enviar portapapeles**. iOS muestra encima un pequeño botón **Pegar**: tócalo para permitir la lectura.

### Android

1. Abre la app de Tailscale y comprueba que está conectada.
2. Abre la dirección del servidor en **Chrome**.
3. Abre el menú ⋮ y elige **Instalar aplicación** o **Añadir a pantalla de inicio**.
4. Abre Copyquay desde la pantalla de inicio.

Una vez instalada, Copyquay aparece también en el menú Compartir de Android. Comparte un texto, un enlace o una imagen desde cualquier app y llega a tus otros dispositivos.

## 9. Limita quién puede usarlo

Quien pueda usar el servidor puede leer el historial y añadir recortes, y lo que añade se escribe directamente en el portapapeles de cada ordenador con el agente. Un dispositivo comprometido podría, por ejemplo, dejarte un comando listo para pegar en la terminal. En ordenadores delicados, usa el agente con `--send-only`.

Por defecto, el servidor solo acepta dispositivos del mismo usuario de Tailscale que lo aprobó en el paso 5. Si todos tus dispositivos usan tu propia cuenta, no tienes que cambiar nada.

Para dejar entrar a otras personas o a dispositivos con etiqueta, elige una de estas opciones:

- `--allow`, para decir exactamente quién entra. Mira [más abajo](#con-la-lista-de-permitidos-del-servidor).
- `--allow-tailnet`, para aceptar a todos los dispositivos que la política de tu tailnet deje llegar al servidor. Úsalo solo junto con una regla como la de abajo.

### Con la política de la tailnet (recomendado)

1. Abre [Access controls](https://login.tailscale.com/admin/acls) en la consola de administración.
2. Añade esto a tu política, cambiando el correo de ejemplo por el tuyo:

   ```json
   {
     "groups": {
       "group:copyquay-users": ["you@example.com"]
     },
     "tagOwners": {
       "tag:copyquay": ["autogroup:admin"]
     },
     "grants": [
       {
         "src": ["group:copyquay-users"],
         "dst": ["tag:copyquay"],
         "ip": ["tcp:443"]
       }
     ]
   }
   ```

3. En [Machines](https://login.tailscale.com/admin/machines), abre el dispositivo `copyquay`, elige **Edit ACL tags** y añade `tag:copyquay`.

Si etiquetas así el servidor, deja de pertenecer a un usuario, así que no arrancará hasta que añadas `--allow` o `--allow-tailnet`.

Las reglas *grants* solo añaden acceso. Si otra regla, como el «permitir todo» por defecto, ya deja a todos llegar a todos los dispositivos, quítala o restríngela. Más detalles en la [referencia de grants](https://tailscale.com/docs/reference/syntax/grants).

### Con la lista de permitidos del servidor

Dile al servidor qué dispositivos, etiquetas o usuarios acepta. Quien se conecte tiene que coincidir con al menos uno. Al usar `--allow` se sustituye la regla de «mismo usuario», así que incluye también tu propio usuario:

```sh
copyquay serve --allow mi-portatil --allow tag:clipboard --allow you@example.com
```

Mejor usa etiquetas y usuarios que nombres de dispositivo. Una entrada por nombre sigue al nombre: si retiras un equipo y otro recibe después el mismo nombre, el nuevo tendrá acceso.

## 10. Uso diario

- **En un ordenador con el agente:** copia y pega como siempre. Lo demás pasa solo.
- **En el móvil o la tablet:** abre Copyquay. El último recorte está arriba. Toca **Copiar último** o toca cualquier recorte de la lista para copiarlo.
- **Enviar desde el móvil:** toca **Enviar portapapeles**. Si el navegador no puede leer el portapapeles, se abre un cuadro: pega ahí el texto o la imagen y toca **Enviar**.
- **Imágenes:** pega o arrastra una imagen a la app web en cualquier dispositivo. Toca una imagen de la lista para copiarla.
- **Guardar algo:** los recortes desaparecen a las 24 horas. Fíjalos con el botón de fijar, o con ⋯ en pantallas táctiles.
- **Buscar:** pulsa Ctrl K o ⌘ K en un ordenador, o toca la lupa en el móvil.
- **Ver tus dispositivos:** en un ordenador aparecen en la barra lateral. En el móvil, el botón de arriba muestra cuántos hay en línea: tócalo para ver la lista.

## 11. Actualizar

1. Descarga la nueva versión, o actualiza el código y vuelve a compilar.
2. Sustituye el programa antiguo en el mismo sitio.
3. Reinicia el servidor y los agentes:

   ```sh
   systemctl --user restart copyquay        # servidor en Linux
   launchctl kickstart -k gui/$(id -u)/dev.copyquay.agent   # agente en macOS
   ```

Al reiniciar el servidor se borra el historial. Los móviles cargan la app nueva la próxima vez que la abres.

## 12. Problemas frecuentes

| Problema | Solución |
| --- | --- |
| La dirección del servidor no carga | Comprueba que Tailscale está conectado en ese dispositivo y que el servidor está en marcha. En la primera visita, espera unos segundos. |
| El navegador avisa del certificado, o el servidor registra un error de certificado | Los certificados HTTPS están desactivados. Actívalos como en el [paso 3](#3-prepara-tu-tailnet) y reinicia el servidor. |
| «Este dispositivo no tiene permiso para usar este servidor» | El dispositivo es de otro usuario de Tailscale o no coincide con `--allow`. Añade su nombre, etiqueta o usuario con `--allow`. |
| El servidor no arranca y pide `--allow` o `--allow-tailnet` | El servidor tiene etiqueta, así que no hay dueño con el que comparar. Usa una de las dos, como en el [paso 9](#9-limita-quién-puede-usarlo). |
| Agente en Linux: «clipboard unavailable» | Instala `wl-clipboard` (Wayland) o `xclip` (X11) y ejecuta el agente dentro de tu sesión de escritorio, no por SSH. |
| macOS: «no se puede abrir porque no se puede verificar el desarrollador» | Ejecuta `xattr -d com.apple.quarantine` sobre el programa, como en el paso 4. |
| iPhone: el icono tiene esquinas blancas o se ve antiguo | Borra Copyquay de la pantalla de inicio y vuelve a añadirlo desde Safari. iOS guarda el icono en caché. |
| iPhone: «Enviar portapapeles» abre un cuadro para pegar | Safari no permitió la lectura. Pega en el cuadro y toca **Enviar**. |
| El historial está vacío tras reiniciar | Es así a propósito: el servidor solo guarda el historial en memoria. |
| «Demasiado grande» | El texto tiene un límite de 1 MiB y las imágenes de 10 MiB. Sube el de imágenes con `--max-image`. |
| «Las imágenes no pueden superar los 40 megapíxeles» | Las imágenes enormes se rechazan para que no cuelguen los móviles. Redúcela antes. |
| «No hay espacio» o «Puedes fijar hasta 100 recortes» | El historial está lleno de fijados. Quita o elimina algunos, o sube `--max-bytes`. |

Para ver qué hace el servidor, mira su registro: `journalctl --user -u copyquay` en Linux, o el archivo de registro del paso 6 en macOS.

## 13. Desinstalar

1. Para y borra los servicios que creaste:

   ```sh
   systemctl --user disable --now copyquay copyquay-agent
   rm ~/.config/systemd/user/copyquay*.service
   ```

   En macOS, ejecuta `launchctl unload` sobre cada plist y bórralo. En Windows, ejecuta `Unregister-ScheduledTask -TaskName "Copyquay hub" -Confirm:$false`, y lo mismo con `"Copyquay agent"`.

2. Borra el programa y la carpeta de estado del servidor: la `--state-dir` que usaste, o `copyquay` dentro de tu carpeta de configuración de usuario.
3. En [Machines](https://login.tailscale.com/admin/machines), elimina el dispositivo `copyquay`.
4. En los móviles, borra la app de la pantalla de inicio.
