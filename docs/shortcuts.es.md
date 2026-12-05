# Atajos de Copyquay para iPhone y iPad

[Read in English](shortcuts.md)

Abre la app Tailscale y comprueba que está **conectada**. Debes poder abrir Copyquay en Safari. Sustituye `https://copyquay.tail1234.ts.net` en todos los pasos por la dirección HTTPS de tu propio servidor.

En Atajos, toca **+** para crear un atajo. Busca las acciones por su nombre y tócalas para añadirlas. Para usar el resultado de una acción anterior, toca el campo de entrada, elige **Seleccionar variable** y toca el resultado bajo esa acción.

## Enviar a Copyquay

Usa este atajo desde el menú Compartir para enviar un fragmento de texto, un enlace o una imagen.

1. Llama al atajo **Enviar a Copyquay**. Abre sus **Detalles** (el botón ⓘ) y activa **Mostrar al compartir**. En la acción **Recibir**, al principio del atajo, selecciona **Texto**, **URL** e **Imágenes**. Si no hay entrada, selecciona **Obtener portapapeles** para que el atajo también funcione con Siri o con un botón.
2. Añade **Obtener tipo** y selecciona **Entrada del atajo**. Añade **Si**, usa el resultado de **Obtener tipo** y elige la condición **es Imagen**.
3. Dentro de **Si**, añade **Convertir imagen**. Selecciona **Entrada del atajo** y elige **PNG**. Puedes elegir JPEG si tus imágenes superan el límite del servidor.
4. Debajo, añade **Obtener contenido de URL** con `https://copyquay.tail1234.ts.net/share`. Despliega la acción y selecciona el método **POST** y el cuerpo de la solicitud **Formulario**. Añade un campo de tipo **Archivo** con la clave `file` y elige el resultado de **Convertir imagen** como valor.
5. En **Si no**, añade **Texto** e inserta la variable **Entrada del atajo**. Añade otra acción **Obtener contenido de URL** con la misma dirección, método **POST** y cuerpo **Formulario**. Añade un campo de tipo **Texto** con la clave `text` y elige el resultado de la acción **Texto** como valor.
6. Guarda el atajo. Comparte un enlace desde Safari o una imagen desde Fotos y elige **Enviar a Copyquay**. Si Atajos pide permiso para conectarse, permite el acceso a tu servidor. Abre Copyquay y comprueba que el recorte aparece en Historial.

Consulta las guías de Apple para [usar el menú Compartir](https://support.apple.com/es-es/guide/shortcuts/apd163eb9f95/ios) y [configurar una petición web](https://support.apple.com/es-es/guide/shortcuts/apd58d46713f/ios).

## Copiar el último recorte de Copyquay

1. Crea un atajo llamado **Copiar el último recorte de Copyquay**. Añade **Obtener cabeceras de URL** con `https://copyquay.tail1234.ts.net/api/clips/latest`.
2. Añade **Obtener valor del diccionario**. Usa el resultado de **Obtener cabeceras de URL** como diccionario y la clave `X-Copyquay-Clip-Id`. Añade **Establecer variable** para guardar ese valor como `ID del recorte`. Si el dispositivo muestra los nombres de las cabeceras en minúsculas, usa `x-copyquay-clip-id`.
3. Añade **Si**, selecciona `ID del recorte` y elige la condición **no tiene ningún valor**. Dentro de **Si**, añade **Mostrar aviso** con «Aún no hay recortes en Copyquay» y después **Detener este atajo**. Añade las siguientes acciones después de **Fin de Si**.
4. Añade otra acción **Obtener valor del diccionario** a partir del resultado original de **Obtener cabeceras de URL**. Usa la clave `ETag` (o `etag` si aparece en minúsculas). Añade **Obtener contenido de URL** para la misma dirección `/api/clips/latest` con método **GET**. En **Cabeceras**, añade `If-Match` y selecciona el valor de ETag con sus comillas. Así la descarga y la confirmación corresponden al mismo recorte aunque otro equipo envíe uno nuevo entre medias.
5. Añade **Si** con el resultado de **Obtener contenido de URL** y la condición **no tiene ningún valor**. Dentro de **Si**, añade **Mostrar aviso** con «El último recorte ha cambiado. Vuelve a ejecutar el atajo» y después **Detener este atajo**.
6. Después de **Fin de Si**, añade **Copiar en el portapapeles** y selecciona el resultado de **Obtener contenido de URL** del paso 4. Conserva su formato original para poder pegar las imágenes como imágenes.
7. Añade otra acción **Obtener contenido de URL**. Escribe `https://copyquay.tail1234.ts.net/api/clips/`, inserta la variable `ID del recorte` justo después de la barra y escribe `/ack` tras la variable. Elige el método **POST** y **Formulario** con cero campos para que el cuerpo vaya vacío. Así Copyquay puede indicar que el dispositivo ha copiado el recorte.
8. Envía un recorte de prueba desde otro dispositivo, ejecuta el atajo y pega en Notas. Comprueba el estado de entrega del recorte en Copyquay.

## Ejecutar los atajos más rápido

- **Botón de acción.** En un iPhone con botón de acción, abre **Ajustes › Botón de acción**, desliza hasta **Atajo**, toca **Seleccionar atajo** y elige uno. Mantén pulsado el botón de acción para ejecutarlo. [Guía del botón de acción de Apple](https://support.apple.com/es-es/guide/shortcuts/apdfea15680b/ios)
- **Tocar atrás.** En un iPhone compatible, abre **Ajustes › Accesibilidad › Tocar › Tocar atrás**. Elige **Tocar dos veces** o **Tocar tres veces** y selecciona un atajo. [Guía de Tocar atrás de Apple](https://support.apple.com/es-es/guide/shortcuts/apd897693606/ios)
- **Siri.** Di «Siri, copiar el último recorte de Copyquay» o «Siri, enviar a Copyquay». Usa el nombre que figura en la app Atajos.
- **iPad.** Ambos atajos funcionan desde la app Atajos y Siri. **Enviar a Copyquay** también aparece en el menú Compartir. Puedes añadir un widget de Atajos a la pantalla de inicio para ejecutarlos con un toque.
