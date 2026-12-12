# Publicación de imágenes y variables

`Core CI` ejecuta Go, aplica el esquema en PostgreSQL temporal, construye la imagen de Core y valida Terraform. Ese workflow no publica imágenes. Descarga imágenes base de Docker Hub y conserva el resultado del build en el runner.

## AWS ECS Fargate

Usa dos repositorios de **ECR privado** en la misma cuenta y región de ECS, `refineryguard-core` y `refineryguard-analytics`. Core, worker y migrador comparten la imagen de Core. Analytics usa su propia imagen. Fargate obtiene ambas del registro usando el rol de ejecución de sus tareas.

Inicia sesión con AWS CLI en la cuenta que quieras usar. Si los repositorios todavía no existen, créalos en la misma región que configures en Terraform.

```powershell
aws ecr create-repository --region us-east-1 --repository-name refineryguard-core
aws ecr create-repository --region us-east-1 --repository-name refineryguard-analytics
```

Después ejecuta el script desde Core. El script publica los commits seleccionados de ambos repositorios y devuelve las dos líneas por digest para `terraform.tfvars`. Usa Windows PowerShell 5.1 o PowerShell 7, AWS CLI, Git, tar y Docker con Buildx.

```powershell
.\scripts\publish-ecr.ps1 -Region us-east-1
```

Para publicar una revisión concreta, usa `-CoreRef` o `-AnalyticsRef` con su SHA o una referencia local. Por defecto toma el último commit de cada checkout. Los archivos locales sin commit, como `.env`, quedan fuera del contexto. Usa un commit aprobado para desplegar. Una imagen solo cambia en ECS al actualizar su referencia en Terraform. Sigue el orden de migración y arranque de la [guía de Terraform](../infra/terraform/README.md).

El PR de Analytics puede incorporarse después. Revisa si su workflow construye o si también publica y qué registro configura. Si automatizas, conserva el CI para los PR y publica desde una rama aprobada, una etiqueta o un flujo manual separado. Para publicar a ECR desde GitHub Actions, cada repositorio puede asumir un rol de AWS por OIDC con permiso para su repositorio ECR.

Docker Hub público también es una opción para ambas imágenes, usando sus digests en Terraform. Un repositorio privado fuera de ECR requiere configurar credenciales de registro en la tarea de ECS. Si eliges una VM con Docker Compose, puedes clonar Core y Analytics en la misma VM y ejecutar `docker compose up -d --build` desde Core. Ese camino construye en la VM. Fargate requiere imágenes publicadas.

## Variables en ECS

Terraform inyecta estos valores. Define sus entradas en `infra/terraform/terraform.tfvars` a partir de la plantilla. El módulo de secretos entrega los ARN a ECS. Guarda los valores en AWS Secrets Manager tras el primer apply. Los ARN de entrada son opcionales para reutilizar secretos existentes.

| Servicio | Variables | Valores |
| --- | --- | --- |
| Core API y worker | `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER` | Host privado de RDS, `5432`, `refineryguard`, `rg_app`. Terraform los asigna. |
| Core API y worker | `DB_SSLMODE`, `DB_SSLROOTCERT`, `DB_PASSWORD` | `verify-full`, certificado incluido en la imagen y secreto `app-db-password`. |
| Core API y worker | `ANALYTICS_URL`, `ANALYTICS_TOKEN` | DNS privado que calcula Terraform y valor del secreto `analytics-token`. |
| Core API | `HTTP_ADDR`, `AUTH_WEB_ORIGIN`, `AUTH_COOKIE_SECURE` | `0.0.0.0:8080`, origen HTTPS de Vercel desde `web_origin` y valor calculado a partir del listener del ALB. |
| Worker | `ANALYTICS_TIMEOUT`, `ANALYTICS_RETRY_BACKOFF` | Opcionales. Usa los valores por defecto de la aplicación si no los configuras en la tarea. |
| Analytics | `ANALYTICS_TOKEN` | Mismo secreto de servicio de Core y worker. |
| Analytics | `LLM_ENABLED`, `LLM_ALLOW_CHALLENGE`, `LLM_API_KEY`, `LLM_MODEL`, `LLM_BASE_URL` | Terraform mantiene el LLM apagado por defecto. Para habilitarlo define `gemini_secret_arn` y `gemini_model`. El modo AWS mantiene `LLM_ALLOW_CHALLENGE=0`. |
| Migrador | `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_SSLMODE`, `DB_SSLROOTCERT` | Configuración de RDS con usuario `rg_migrator` y TLS verificado. |
| Migrador | `DB_PASSWORD`, `APP_DB_PASSWORD` | Contraseña administrada por RDS y secreto que usará `rg_app`. |
| Migrador | `BOOTSTRAP_USERNAME`, `AUTH_DEMO_PASSWORD` | Usuario inicial opcional y contraseña desde `bootstrap_password_secret_arn`. |
| RDS | Parámetros de Terraform | No requiere archivo `.env`. RDS administra el secreto del usuario de migración. |
| Frontend en Vercel | Rutas relativas `/api/v1` | Configura el destino del rewrite con `terraform output -raw api_origin`. El origen público de Vercel va en `web_origin`. Frontend solo usa la cookie y el CSRF de la sesión. |

Para probar el login en una base nueva, llena `bootstrap_password_secret_arn` antes de ejecutar la tarea de migración. `bootstrap_username` toma el valor `admin` por defecto.

```hcl
# Opcionales. Sustituye los valores de ejemplo por los de tu cuenta.
# bootstrap_password_secret_arn = "arn:aws:secretsmanager:us-east-1:123456789012:secret:rg-bootstrap-REPLACE"
# bootstrap_username = "admin"
# gemini_secret_arn = "arn:aws:secretsmanager:us-east-1:123456789012:secret:rg-gemini-REPLACE"
# gemini_model = "MODELO_HABILITADO_EN_TU_CUENTA"
```

En modo sin dominio, `api_origin` es HTTP. Úsalo para la demo con datos ficticios. El tramo desde el proxy de Vercel hasta el ALB seguirá por HTTP aunque el navegador entre a Vercel por HTTPS.

## Variables con Docker Compose

Copia [la plantilla de Core](../.env.example) a `.env`. Cambia `DB_PASSWORD` y `ANALYTICS_TOKEN`. Compose conecta PostgreSQL por `DB_HOST=postgres`, Analytics por `ANALYTICS_URL=http://analytics:8001` y publica Nginx en `NGINX_PORT=8088`.

Si necesitas Gemini, guarda [la plantilla de Analytics](../infra/analytics.env.example) como `../refineryguard-analytics/.env` si el archivo todavía no existe. Completa `LLM_API_KEY` y `LLM_MODEL`. En el `.env` de Core define `ANALYTICS_LLM_ENABLED=1`. Activar `ANALYTICS_LLM_ALLOW_CHALLENGE=1` permite probar el chat con evidencia ficticia del reto. Ninguna clave se configura en Frontend.
