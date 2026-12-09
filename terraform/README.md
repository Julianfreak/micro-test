# Despliegue de desarrollo en AWS

Esta configuración provisiona una VPC, un Application Load Balancer, CloudFront con HTTPS, dos servicios ECS Fargate, dos repositorios ECR, PostgreSQL privado en RDS, CloudWatch Logs y secretos vacíos en Secrets Manager. No configura CI/CD.

CloudFront aporta un hostname HTTPS de AWS aunque todavía no tengas dominio. El ALB solo acepta conexiones desde las direcciones de origen de CloudFront; RDS no tiene acceso público. Las tareas ECS usan subredes públicas para evitar un NAT Gateway en este entorno de desarrollo, pero sus puertos solo aceptan tráfico desde el ALB.

## Requisitos

- Terraform 1.5 o superior.
- AWS CLI y Docker.
- Una cuenta AWS y credenciales configuradas localmente mediante un perfil/rol. No guardes claves en el repositorio ni en archivos `.tf`.
- Permisos para crear VPC, EC2, ALB, CloudFront, ECS, ECR, IAM, RDS, Secrets Manager y CloudWatch Logs.
- Al menos dos zonas de disponibilidad disponibles en la región.
- Credenciales OAuth de Google para habilitar el inicio de sesión web.

El estado Terraform queda local por defecto. No lo compartas ni lo subas a Git. Si varias personas van a operar la infraestructura, configura un backend remoto S3 con versionado, cifrado y bloqueo antes de trabajar en paralelo.

## Crear la infraestructura

Desde la raíz del repositorio:

```bash
aws sts get-caller-identity
cd terraform
terraform init
terraform fmt -check -recursive
terraform validate
terraform plan
terraform apply
```

La aplicación de Terraform crea la infraestructura, pero deja ambas tareas en cero (`api_task_count = 0`, `web_task_count = 0`). Así no intenta arrancar imágenes que todavía no existen ni la API sin sus secretos. El despliegue de CloudFront puede tardar varios minutos.

Guarda los valores de estos outputs:

```bash
terraform output application_url
terraform output google_redirect_url
terraform output api_ecr_repository_url
terraform output web_ecr_repository_url
terraform output database_endpoint
terraform output database_master_secret_arn
terraform output -json application_secret_arns
```

## Configurar secretos

En AWS Secrets Manager, agrega una primera versión a cada secreto existente cuyo ARN aparece en `application_secret_arns`. No introduzcas valores secretos en Terraform: el estado no debe contenerlos. La tarea API necesita estos nombres exactos:

| Secreto | Valor |
|---|---|
| `DATABASE_URL` | DSN `postgres://usuario:contraseña@host:5432/micro_test?sslmode=require`, usando las credenciales de RDS; codifica los caracteres especiales de la contraseña para URL |
| `JWT_USERNAME` | Usuario para emitir tokens de clientes API |
| `JWT_PASSWORD` | Contraseña fuerte para emitir tokens |
| `JWT_SECRET` | Clave aleatoria de al menos 32 bytes |
| `GOOGLE_CLIENT_ID` | ID del cliente OAuth web de Google |
| `GOOGLE_CLIENT_SECRET` | Secreto del cliente OAuth de Google |
| `GOOGLE_REDIRECT_URL` | Output `google_redirect_url`; registra exactamente la misma URI en Google Cloud |
| `COOKIE_SECURE` | `true` |

RDS genera y guarda la contraseña maestra en el secreto indicado por `database_master_secret_arn`. Recupera ese valor desde la consola de Secrets Manager y úsalo para formar el DSN; no lo copies a un archivo versionado. Genera el secreto JWT, por ejemplo, localmente con `openssl rand -hex 32`.

En Google Cloud Console, registra el output `google_redirect_url` como URI de redireccionamiento autorizada del cliente OAuth de tipo aplicación web.

## Publicar imágenes y arrancar las tareas

Autentícate en ECR y publica ambas imágenes con una etiqueta nueva. Sustituye `REGION` si configuraste otra región:

```bash
aws ecr get-login-password --region REGION \
  | docker login --username AWS --password-stdin "$(aws sts get-caller-identity --query Account --output text).dkr.ecr.REGION.amazonaws.com"

API_REPO="$(terraform output -raw api_ecr_repository_url)"
WEB_REPO="$(terraform output -raw web_ecr_repository_url)"

docker build -t "$API_REPO:dev-1" -f ../Dockerfile ..
docker build -t "$WEB_REPO:dev-1" -f ../web/Dockerfile ../web
docker push "$API_REPO:dev-1"
docker push "$WEB_REPO:dev-1"
```

Después de cargar los secretos y publicar las imágenes, activa las tareas:

```bash
terraform apply \
  -var="image_tag=dev-1" \
  -var="api_task_count=1" \
  -var="web_task_count=1"
```

Cuando ECS esté saludable, abre `terraform output -raw application_url`. Para desplegar una imagen nueva, usa una etiqueta inmutablemente distinta y vuelve a aplicar Terraform con esa etiqueta.

## Costos y eliminación

Aunque las tareas estén en cero, ALB, RDS y CloudFront pueden generar cargos mientras existan. Este diseño es para desarrollo: RDS no tiene Multi-AZ, los logs se retienen 7 días y la base de datos no tiene protección contra eliminación. No lo uses como configuración de producción sin revisar disponibilidad, backups, TLS entre CloudFront y ALB, límites de acceso, observabilidad, costos y recuperación ante desastres.

Para eliminar los recursos creados por esta configuración:

```bash
terraform destroy
```

Esto elimina también la base de datos y los repositorios ECR. Exporta cualquier dato que quieras conservar antes de destruir.
