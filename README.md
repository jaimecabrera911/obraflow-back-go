# ObraFlow Backend (Go)

Migración completa del backend multi-tenant de **ObraFlow** de NestJS/TypeScript a **Go** (`chi` + `pgx/v5`), manteniendo al 100% los contratos HTTP, códigos de error, validaciones, permisos RBAC, plantillas de correo y esquema PostgreSQL.

## Stack

- **HTTP Router**: `github.com/go-chi/chi/v5`
- **Base de datos**: PostgreSQL con `github.com/jackc/pgx/v5/pgxpool`
- **Autenticación**: JWT HS256 (`golang-jwt/jwt/v5`) + Argon2id (`golang.org/x/crypto/argon2`) + Refresh tokens opacos rotativos con detección de reuso por familia
- **Correos**: Plantillas HTML embebidas (`html/template`), transporte `file` (`var/mail`) o `smtp`
- **Documentación OpenAPI**: `/api/v1/docs` (Swagger UI) y `/api/v1/docs-json`

## Estructura

```text
cmd/
  api/                    # Servidor HTTP (/api/v1)
  migrate/                # Ejecutor de migraciones SQL
  create-platform-admin/  # CLI para crear/promover superadmin de plataforma
internal/
  app/                    # Router principal y cableado de dependencias
  auth/                   # Registro, verificación, login, refresh, logout, switch-tenant, perfil, password reset, catálogo de permisos
  branches/               # Sucursales del tenant
  config/                 # Carga y validación de variables de entorno (.env)
  crm/                    # Clientes, contactos, tratos (kanban/pipeline), cotizaciones y actividades
  crypto/                 # Argon2id, tokens SHA-256 y JWT HS256
  db/                     # Conexión pgxpool y runner de migraciones
  docs/                   # Swagger UI + OpenAPI 3.0 JSON
  httpx/                  # Respuestas JSON, ApiError, Optional[T] y validadores
  invitations/            # Invitaciones y aceptación (cuenta nueva / existente)
  mail/                   # Mailer file/smtp y plantillas HTML embebidas
  members/                # Gestión de miembros del tenant
  middleware/             # Guards de JWT, permisos RBAC en tiempo real y platform admin
  platform/               # Administración de plataforma (superadmin)
  projects/               # Conversión de tratos ganados a obras y presupuesto base
  ratelimit/              # Rate limiting por IP, email y tenant
  roles/                  # Catálogo de permisos y roles personalizados
  tenants/                # Tenant actual
migrations/               # Migraciones SQL secuenciales (0001..0009)
```

## Uso rápido

1. Copia `.env.example` a `.env` y configura `DATABASE_URL`, `APP_URL` y `JWT_SECRET` (mínimo 32 caracteres).
2. Aplica las migraciones en PostgreSQL:
   ```bash
   go run ./cmd/migrate
   ```
3. (Opcional) Crea el administrador de plataforma:
   ```bash
   PLATFORM_ADMIN_EMAIL=admin@obraflow.local PLATFORM_ADMIN_PASSWORD="tu-password-seguro" go run ./cmd/create-platform-admin
   ```
4. Ejecuta el servidor:
   ```bash
   go run ./cmd/api
   ```
5. Ejecuta las pruebas:
   ```bash
   go test ./...
   ```
