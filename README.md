# Micro-Test Inventory API

Microservicio de inventario desarrollado en Go. Sirve como base de referencia para construir servicios HTTP con persistencia, validación, pruebas automatizadas y ejecución reproducible.

## Funcionalidades

- API REST para crear, listar, consultar, actualizar y eliminar artículos.
- Galería de hasta cinco imágenes por carga y 5 MiB por archivo, almacenadas en PostgreSQL.
- PostgreSQL con creación automática de la tabla al iniciar el servicio.
- Validación de solicitudes JSON y errores HTTP consistentes.
- Inicio de sesión web con usuario y contraseña locales o con Google OpenID Connect (Authorization Code + PKCE), cookies HttpOnly y JWT de sesión de 24 horas.
- JWT Bearer con credenciales configuradas por entorno para clientes API.
- Chequeos de salud diferenciados: liveness y readiness.
- Apagado graceful y límites de tiempo para las conexiones HTTP.
- Arquitectura hexagonal: aplicación y dominio aislados de los adaptadores HTTP y PostgreSQL.
- Pruebas unitarias del servicio con un repositorio en memoria y del adaptador HTTP con casos simulados.
- Imágenes Docker multi-stage y entorno local con Docker Compose para PostgreSQL, API y frontend.
- OpenAPI/Swagger en `/swagger/index.html`.
- Interfaz web responsive en React para iniciar sesión y gestionar el inventario.
- CI con validación de Terraform, compilación y lint del frontend, pruebas Go con `-race`, formato, `go vet` y build de las imágenes Docker.

## Requisitos

- Go 1.23.3.
- Docker Engine y Docker Compose v2.
- OpenSSL para generar las credenciales de desarrollo del ejemplo.
- `jq` para el ejemplo de cliente API con `curl`.

## Inicio rápido

Desde la raíz del repositorio, copia el archivo de entorno y configura el cliente OAuth de Google como se describe en [Configurar Google OAuth](#configurar-google-oauth):

```bash
cp .env.example .env
```

Completa `.env` con el ID y el secreto de cliente de Google según [Configurar Google OAuth](#configurar-google-oauth) si usarás ese método de acceso. Reemplaza `JWT_USERNAME` y `JWT_PASSWORD` por las credenciales locales de inicio de sesión y configura `JWT_SECRET` con `openssl rand -hex 32`; las mismas credenciales también sirven para solicitar JWT Bearer de API. `.env` es local, está excluido de Git y del contexto de Docker, y no debe compartirse ni usarse como almacén de secretos en producción.

Luego construye e inicia el stack:

```bash
docker compose up --build -d
```

Ese comando construye e inicia **PostgreSQL, la API y la interfaz web**. No hace falta abrir otra terminal ni ejecutar comandos de npm para usar la aplicación: cuando los contenedores estén listos, abre `http://localhost:8082`.

Verifica el estado y los logs:

```bash
docker compose ps
docker compose logs -f
```

La interfaz web queda disponible en `http://localhost:8082`; Nginx escucha en el puerto `8080` dentro del contenedor y Compose publica ese servicio en el puerto `8082` del equipo. Nginx sirve los recursos estáticos y reenvía `/auth`, `/health`, `/items` y `/swagger` a la API mediante la red interna de Compose. La API también queda disponible directamente en `http://localhost:8089` y Swagger en `http://localhost:8089/swagger/index.html`.
Si necesitas otro puerto de interfaz, define `WEB_PORT` (por ejemplo, `WEB_PORT=8083`) y actualiza `GOOGLE_REDIRECT_URL` a `http://localhost:8083/auth/google/callback`; registra esa misma URI en Google Cloud.
PostgreSQL conserva los datos en el volumen `postgres_data`; `docker compose down` detiene los servicios sin borrar ese volumen.

Para detener los servicios:

```bash
docker compose down
```

> En desarrollo, Compose usa credenciales locales de ejemplo. Cámbialas y gestiona los secretos de forma segura antes de desplegar el servicio fuera de un entorno local.

Si Docker devuelve `x509: certificate signed by unknown authority` al descargar módulos, configura `GO_CA_CERT_FILE` con la ruta al bundle de CA confiable del host y vuelve a construir:

```bash
GO_CA_CERT_FILE=/ruta/al/ca-bundle.crt docker compose up --build -d
```

En Linux, por defecto se usa `/etc/ssl/certs/ca-certificates.crt`. La CA adicional se monta como secreto solo durante la etapa de build; la verificación TLS no se desactiva y el certificado adicional no se copia a la imagen final.

## API

Cada artículo tiene un SKU único, un nombre y una cantidad no negativa:

```json
{
  "sku": "SKU-001",
  "name": "Teclado",
  "quantity": 12
}
```

| Método | Ruta | Descripción |
|---|---|---|
| `GET` | `/items` | Lista los artículos |
| `POST` | `/items` | Crea un artículo; responde `409` si el SKU ya existe o se reutiliza una clave con otro contenido |
| `GET` | `/items/{sku}` | Consulta un artículo |
| `PUT` | `/items/{sku}` | Actualiza el artículo; el SKU del cuerpo debe coincidir con la ruta |
| `POST` | `/items/{sku}/decrement` | Descuenta/reserva unidades atómicamente; requiere `{"quantity":N}` con `N > 0`, responde `409` si no hay stock suficiente; acepta `Idempotency-Key` |
| `DELETE` | `/items/{sku}` | Elimina un artículo |
| `GET` | `/items/{sku}/images` | Lista las imágenes de un artículo |
| `POST` | `/items/{sku}/images` | Sube imágenes como `multipart/form-data`, usando el campo `images` |
| `GET` | `/items/{sku}/images/{imageID}` | Sirve una imagen del artículo |
| `GET` | `/health/live` | Indica que el proceso está activo |
| `GET` | `/health/ready` | Comprueba que PostgreSQL responde |
| `GET` | `/health` | Alias de readiness, conservado por compatibilidad |
| `POST` | `/auth/login` | Inicia sesión web con `JWT_USERNAME` y `JWT_PASSWORD` |
| `GET` | `/auth/session` | Comprueba la sesión web actual |
| `POST` | `/auth/token` | Emite un JWT Bearer para clientes API |
| `GET` | `/auth/google/login` | Inicia el flujo Google OpenID Connect |
| `GET` | `/auth/google/callback` | Valida la respuesta de Google y establece la sesión web |
| `POST` | `/auth/logout` | Cierra la sesión eliminando la cookie |

Las rutas protegidas aceptan `Authorization: Bearer <token>` o la cookie de sesión `HttpOnly`. `/auth/login`, `/auth/token`, las rutas OAuth de Google, `/auth/logout` y las sondas `/health`, `/health/live` y `/health/ready` son públicas; `/auth/session`, Swagger, las rutas de inventario y las de imágenes requieren autenticación. Las sondas de salud usan `Cache-Control: no-store` y no exponen datos de inventario ni credenciales. La cookie y los JWT expiran después de 24 horas. El inicio con usuario y contraseña valida las credenciales configuradas en `JWT_USERNAME` y `JWT_PASSWORD`; Google usa OpenID Connect con Authorization Code + PKCE y valida `state`, `nonce`, firma, emisor, audiencia, expiración y correo verificado. El token de Google no se expone al navegador ni se almacena; el backend emite su propia cookie de sesión. `/auth/token` emite JWT Bearer para clientes API. Las imágenes admitidas son JPEG, PNG, GIF y WebP; se aceptan hasta cinco imágenes por carga, con un máximo de 5 MiB cada una. Toda sesión autenticada comparte el mismo inventario global; no hay separación por usuario ni roles.
`POST /items` acepta opcionalmente `Idempotency-Key`: durante 24 horas, repetir la misma clave y el mismo contenido devuelve el resultado original; reutilizar la clave con otro contenido responde `409`. Sin esa cabecera, se conserva el comportamiento actual.

Para consumir o reservar stock concurrentemente, usa `POST /items/{sku}/decrement` con un cuerpo como `{"quantity":2}`. PostgreSQL aplica la resta y la condición de stock suficiente en una sola operación atómica: las solicitudes que excedan el inventario reciben `409`, y la cantidad nunca queda negativa por esta ruta. Una cantidad no positiva responde `400` y un SKU inexistente `404`. `PUT /items/{sku}` sigue reemplazando la cantidad indicada y conserva semántica de última escritura gana; no lo uses para descontar stock concurrentemente.

Esta ruta acepta opcionalmente `Idempotency-Key` (de 1 a 255 bytes). Conserva durante 24 horas el resultado asociado a esa clave y a la combinación de SKU y cantidad: repetir una solicitud idéntica devuelve el resultado original sin volver a descontar; usar la misma clave con otro SKU o cantidad responde `409`. También se repiten los resultados de falta de stock (`409`) o SKU inexistente (`404`), aunque el inventario cambie después. Las solicitudes inválidas (`400`) no consumen ni registran la clave. En reintentos, el cliente debe enviar la misma clave y el mismo cuerpo.

Para probar la API localmente en Insomnia, usa HTTP (el servidor local no configura TLS):

1. Crea una solicitud `POST` a `http://localhost:8089/auth/token`.
2. Selecciona cuerpo JSON y envía `{"username":"<JWT_USERNAME>","password":"<JWT_PASSWORD>"}`, usando los valores configurados localmente en `.env`.
3. Copia `access_token` de la respuesta y configúralo como autenticación Bearer en las solicitudes protegidas, por ejemplo `GET http://localhost:8089/items`.

Para usar la API desde `curl`, solicita el JWT en `/auth/token` y envíalo como Bearer:

```bash
set -a
. ./.env
set +a

ACCESS_TOKEN=$(curl -sS -X POST http://localhost:8089/auth/token \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"$JWT_USERNAME\",\"password\":\"$JWT_PASSWORD\"}" \
  | jq -r .access_token)

curl -X POST http://localhost:8089/items \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: 550e8400-e29b-41d4-a716-446655440000' \
  -d '{"sku":"SKU-001","name":"Teclado","quantity":12}'
```

Para descontar stock y hacer que los reintentos de esa operación no lo descuenten dos veces:

```bash
curl -X POST http://localhost:8089/items/SKU-001/decrement \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: 550e8400-e29b-41d4-a716-446655440001' \
  -d '{"quantity":2}'
```

La interfaz web conserva la cookie HttpOnly al recargar la página. Para cerrar la sesión, envía `POST /auth/logout` desde la web.

Las solicitudes inválidas responden `400`, las credenciales incorrectas o tokens ausentes/inválidos `401`, los recursos inexistentes `404` y los SKU duplicados `409`. Las respuestas de error usan el formato:

```json
{
  "error": "inventory item already exists"
}
```

La especificación OpenAPI está disponible en Swagger UI y en `docs/swagger.json` / `docs/swagger.yaml`.

## Configuración

| Variable | Valor predeterminado | Descripción |
|---|---|---|
| `PORT` | `8089` | Puerto HTTP, entre 1 y 65535 |
| `DATABASE_URL` | `postgres://micro_test:micro_test@localhost:5432/micro_test?sslmode=disable` | DSN de conexión a PostgreSQL |
| `JWT_USERNAME` | — | Usuario local para iniciar sesión y solicitar un token |
| `JWT_PASSWORD` | — | Contraseña local para iniciar sesión y solicitar un token |
| `JWT_SECRET` | — | Clave de firma HS256 requerida; mínimo 32 bytes |
| `GOOGLE_CLIENT_ID` | — | ID del cliente OAuth 2.0 de Google |
| `GOOGLE_CLIENT_SECRET` | — | Secreto del cliente OAuth 2.0 de Google |
| `WEB_PORT` | `8082` | Puerto del equipo en el que se publica la interfaz web |
| `GOOGLE_REDIRECT_URL` | `http://localhost:8082/auth/google/callback` | URI de retorno registrada en Google Cloud; usa HTTPS fuera de localhost |
| `COOKIE_SECURE` | `false` | Activa el atributo `Secure` de la cookie; debe ser `true` detrás de HTTPS en producción |

### Configurar Google OAuth

1. En Google Cloud Console, crea un proyecto y configura la pantalla de consentimiento OAuth.
2. Crea un ID de cliente OAuth de tipo **Aplicación web**.
3. En **URI de redireccionamiento autorizados**, registra exactamente `http://localhost:8082/auth/google/callback`.
4. Copia el ID de cliente y el secreto en `GOOGLE_CLIENT_ID` y `GOOGLE_CLIENT_SECRET` dentro de `.env`; no los incluyas en Git.
5. Inicia el stack con `docker compose up --build -d` y abre `http://localhost:8082`.

Mientras la pantalla de consentimiento esté en modo **Prueba**, Google solo permitirá iniciar sesión a las cuentas que agregues como usuarios de prueba. Para aceptar cuentas generales, configura y publica la aplicación según los requisitos de verificación de Google. Si cambias `WEB_PORT`, actualiza `GOOGLE_REDIRECT_URL` y registra la misma URI exacta en Google Cloud. En un entorno público usa HTTPS, define `COOKIE_SECURE=true` y guarda los secretos en un gestor de secretos.

Si Google muestra `Error 401: invalid_client`, el `GOOGLE_CLIENT_ID` configurado no corresponde a un cliente OAuth válido. Copia el ID y el secreto del cliente de tipo **Aplicación web** correcto desde Google Cloud; verifica también que la URI de retorno autorizada coincida exactamente. Mientras corriges esa configuración, puedes iniciar sesión con el usuario y la contraseña definidos en `JWT_USERNAME` y `JWT_PASSWORD`.

Para ejecutar el servicio directamente con Go, inicia PostgreSQL por separado y carga las variables configuradas en `.env` (Go no lee ese archivo automáticamente):

```bash
set -a
. ./.env
set +a
DATABASE_URL='postgres://micro_test:micro_test@localhost:5432/micro_test?sslmode=disable' go run .
```

La tabla de inventario se crea automáticamente al arrancar.

## Interfaz web

La aplicación React + TypeScript está en `web/`. Compose construye sus recursos estáticos en una etapa Node.js y los sirve con Nginx sin privilegios. El proxy mantiene frontend y API bajo el mismo origen, por lo que la cookie de sesión `HttpOnly` funciona sin configuración adicional de CORS.

### Desarrollo opcional del frontend

El flujo normal no requiere estos pasos: úsalos **solo si vas a modificar el frontend y necesitas recarga en caliente**. Compose debe tener iniciados PostgreSQL y la API para que Vite pueda reenviarles las solicitudes:

```bash
cd web
npm ci
npm run dev
```

En este modo alternativo, abre `http://localhost:5173`. Vite reenvía las solicitudes al backend en `http://localhost:8089`. Para comprobar manualmente la compilación de producción del frontend:

```bash
cd web
npm run build
```

Para iniciar sesión con Google mientras usas Vite, configura `GOOGLE_REDIRECT_URL=http://localhost:5173/auth/google/callback` y registra exactamente esa URI en Google Cloud.

Para un despliegue público, termina HTTPS en un proxy o balanceador, configura `COOKIE_SECURE=true` y reemplaza las credenciales locales por secretos gestionados fuera del repositorio. Registra en Google Cloud el callback público exacto configurado en `GOOGLE_REDIRECT_URL`. La imagen de frontend incluye comprobación de salud; el volumen persistente solo contiene datos de PostgreSQL.

## Despliegue en AWS con Terraform

El directorio [`terraform/`](./terraform/README.md) contiene una base de infraestructura para desarrollo con ECS Fargate, RDS PostgreSQL privado, ECR, ALB y CloudFront con HTTPS. No incluye CI/CD; las imágenes se publican manualmente. Las tareas quedan detenidas al crear la infraestructura y se activan después de cargar los secretos y publicar las imágenes. Consulta la guía de Terraform para requisitos, configuración de Google OAuth, despliegue, costos y eliminación.

## Desarrollo y validación

```bash
test -z "$(gofmt -l .)"
go test -race ./...
go vet ./...
go build ./...
```

Para generar un perfil de cobertura y consultar el porcentaje por función y el total:

```bash
go test -race -coverprofile=coverage.out -covermode=atomic ./...
go tool cover -func=coverage.out
```

Para explorar la cobertura en el navegador:

```bash
go tool cover -html=coverage.out
```

El workflow de CI también genera la cobertura y muestra su resumen en el resumen de la ejecución de GitHub Actions.

Las pruebas unitarias del núcleo usan un repositorio en memoria y no requieren PostgreSQL. La prueba de integración del adaptador PostgreSQL se habilita con `TEST_DATABASE_URL` y verifica operaciones CRUD e idempotencia contra una base de datos dedicada; CI levanta una instancia efímera para ejecutarla. No apuntes esa variable a una base con datos que quieras conservar: la prueba crea y elimina registros de integración.

Para regenerar la documentación Swagger después de modificar las anotaciones:

```bash
go run github.com/swaggo/swag/cmd/swag@v1.16.6 init --generalInfo main.go --dir . --output docs --parseInternal
```

El workflow de GitHub Actions está en `.github/workflows/ci.yml`. Valida Terraform 1.17.3 con formato, inicialización sin backend y `terraform validate`; además, usa Go 1.23.3 y valida el proyecto en los pushes y pull requests a `main`.

## Estructura del proyecto

```text
.
├── docs/                         # OpenAPI generado con Swaggo
├── web/                          # Interfaz React + TypeScript (Vite) y su imagen Nginx
├── internal/
│   ├── auth/                     # Credenciales y creación/validación de JWT
│   ├── httpapi/                  # Endpoints y middleware HTTP, con sus pruebas
│   ├── inventory/                # Dominio, puerto de salida y servicio de aplicación
│   └── postgres/                 # Adaptador de persistencia y migraciones
│       └── migrations/
│           ├── 001_inventory_items.sql
│           └── 002_idempotency_requests.sql
├── .github/workflows/ci.yml
├── Dockerfile                    # Build multi-stage con runtime mínimo
├── docker-compose.yml            # PostgreSQL, API y frontend para desarrollo local
├── go.mod
└── main.go
```
