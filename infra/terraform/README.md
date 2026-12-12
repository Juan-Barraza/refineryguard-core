# RefineryGuard en AWS y Vercel

Terraform aprovisiona una VPC en dos zonas con salida NAT por zona. Un ALB (HTTPS con dominio si se configura `certificate_arn`, o HTTP por defecto en el DNS del ALB si se omite) publica Core. ECS Fargate ejecuta Core, el worker y Analytics en servicios independientes sin IP pública. Core encuentra Analytics por Cloud Map y lo autentica mediante un token de servicio. PostgreSQL 16 corre en RDS privado Multi-AZ, cifrado, con respaldos automáticos y protección contra borrado. El worker comparte la imagen de Core y usa otro punto de entrada.

| Módulo | Recursos |
| --- | --- |
| `modules/vpc` | VPC, subredes públicas y privadas, rutas y NAT |
| `modules/ecs` | Definición de tarea, rol de ejecución, logs y servicio opcional para Core, worker, Analytics y migración |
| `modules/rds` | PostgreSQL, grupo de subredes y parámetros |
| `modules/secrets` | Entradas de Secrets Manager para token y contraseña de aplicación, con ARN para ECS |
| Raíz | HTTPS con ACM, DNS en Route 53, reglas de red y descubrimiento privado |

[Publicación en ECR y variables por servicio](../../docs/REGISTRY_AND_ENV.md)

## Preparación

Usa una zona pública de Route 53 y un certificado ACM emitido para la API en la misma región que el ALB si vas a publicar con dominio propio y HTTPS; si los omites (`certificate_arn`, `zone_id` y `api_hostname`), Terraform expone Core por HTTP (`:80`) usando el DNS del ALB (`api_origin`) para entornos sin dominio. Crea o selecciona un bucket S3 de estado con versionado, cifrado y acceso restringido. Usa ECR con las imágenes AMD64 de Core y Analytics identificadas por digest. La imagen de Core debe incluir el Dockerfile y la migración de esta versión.

Desde la raíz de Core, puedes preparar las imágenes en repositorios ECR existentes con estos comandos. Define `AWS_REGION`, `ECR_REGISTRY` y un `RELEASE_TAG` único antes de ejecutarlos.

```bash
aws ecr get-login-password --region "$AWS_REGION" | docker login --username AWS --password-stdin "$ECR_REGISTRY"
docker buildx build --platform linux/amd64 -f infra/Dockerfile --push -t "$ECR_REGISTRY/refineryguard-core:$RELEASE_TAG" .
docker buildx build --platform linux/amd64 --push -t "$ECR_REGISTRY/refineryguard-analytics:$RELEASE_TAG" ../refineryguard-analytics
aws ecr describe-images --repository-name refineryguard-core --image-ids imageTag="$RELEASE_TAG" --query 'imageDetails[0].imageDigest' --output text
aws ecr describe-images --repository-name refineryguard-analytics --image-ids imageTag="$RELEASE_TAG" --query 'imageDetails[0].imageDigest' --output text
```

Por defecto el módulo de secretos crea las entradas del token de Analytics y de la contraseña de `rg_app`. Si ya existen, puedes indicar sus ARN en `analytics_token_secret_arn` y `app_db_password_secret_arn` para reutilizarlas. Guarda un valor de texto sin JSON en cada entrada usando la consola de Secrets Manager. Usa la clave administrada por Secrets Manager. RDS administra su propio secreto de migración. Terraform conecta los ARN con ECS y los valores se mantienen en Secrets Manager. Para crear la primera cuenta ADMIN, agrega el ARN opcional `bootstrap_password_secret_arn` con una contraseña de producción distinta y define `bootstrap_username`. Retira ese ARN de la configuración después de la inicialización.

Gemini es opcional. Configura `gemini_secret_arn` y `gemini_model` si lo habilitas. El envío de evidencia de inventario al proveedor permanece desactivado con `LLM_ALLOW_CHALLENGE=0`.

## Primer aprovisionamiento

Desde `infra/terraform`, copia los archivos de ejemplo a `backend.hcl` y `terraform.tfvars`, y sustituye los valores. Ejecuta con credenciales AWS del entorno de producción y `start_services = false`.

```sh
terraform init -backend-config=backend.hcl
terraform plan -out=production.tfplan
terraform apply production.tfplan
```

Reemplaza los dos digests de ejemplo por las referencias que imprime el script de publicación. Puedes omitir `web_origin` hasta que exista Frontend. Para usar el DNS HTTP del ALB, omite también `certificate_arn`, `api_hostname` y `zone_id`.

La primera aplicación crea la infraestructura y deja los servicios en escala cero. Ejecuta `terraform output -json service_secret_arns` para identificar los secretos y guarda sus valores en Secrets Manager antes de ejecutar la tarea de migración. Si reutilizas secretos, confirma que ya tienen un valor vigente. Luego ejecuta la tarea en esa misma región. El ejemplo usa Bash y AWS CLI. Configura la región de AWS CLI antes de ejecutarlo.

```bash
set -euo pipefail
cluster=$(terraform output -raw cluster)
migration=$(terraform output -raw migration_task)
network=$(terraform output -raw migration_network)

task=$(aws ecs run-task --cluster "$cluster" --launch-type FARGATE \
  --task-definition "$migration" --network-configuration "$network" \
  --query 'tasks[0].taskArn' --output text)
test -n "$task" && test "$task" != None
aws ecs wait tasks-stopped --cluster "$cluster" --tasks "$task"
status=$(aws ecs describe-tasks --cluster "$cluster" --tasks "$task" \
  --query 'tasks[0].containers[?name==`app`].exitCode | [0]' --output text)
test "$status" = 0
```

La tarea aplica las migraciones faltantes en orden, conserva las ya aplicadas y da a `rg_app` acceso de operación sin permisos de esquema. Activa `start_services = true`, revisa el plan y aplica. Comprueba `/readyz` en `api_origin` (HTTPS si configuraste dominio/ACM, o HTTP sobre el DNS del ALB), una sesión desde Vercel y un análisis hasta `SUCCEEDED`. Registra el digest de ambas imágenes.

## Vercel

Crea el proyecto desde el repositorio que mantiene el equipo de Frontend, selecciona Vite y configura el dominio cuyo origen pusiste en `web_origin`. El navegador llama a rutas relativas. El equipo puede aplicar estos rewrites, con la regla de API antes del fallback de la SPA.

```json
{
  "rewrites": [
    { "source": "/api/v1/:path*", "destination": "https://api.example.com/api/v1/:path*" },
    { "source": "/((?!api/).*)", "destination": "/index.html" }
  ]
}
```

Publica con el dominio configurado y comprueba que las peticiones conservan cookie y CSRF. Core permite el origen exacto de la aplicación para escrituras detrás del proxy. La sesión usa cookie segura y las respuestas autenticadas llevan `Cache-Control: no-store`. Los dominios dinámicos de preview requieren un entorno separado.

## Actualizaciones y operación

Publica nuevas imágenes por digest. Si cambia el esquema, revisa primero un plan dirigido a `module.migrate` con el nuevo digest de Core, registra esa revisión y ejecuta la tarea. Tras confirmar que terminó con código 0, aplica el plan completo para actualizar Core y worker. Revisa que la migración sea compatible con ambas revisiones durante un despliegue gradual. Para volver atrás, restaura el digest anterior solo si es compatible con el esquema aplicado.

Las tareas registran en CloudWatch y los servicios tienen reversión automática si el despliegue no alcanza estado estable. Conserva los respaldos de RDS y prueba una restauración antes de operar con datos reales. En rotaciones de secretos configura una ventana para actualizar credenciales y recrear las tareas, porque ECS carga los secretos al arrancar. Las subredes, el ALB, los NAT, las tareas y RDS generan cargos desde el aprovisionamiento.

El workflow [Core CI](../../.github/workflows/core-ci.yml) valida Go, aplica las migraciones en PostgreSQL, construye la imagen y valida Terraform. El aprovisionamiento y las publicaciones en AWS se ejecutan desde el entorno autorizado.
