# Arquitectura — decisiones transversales

Todo lo de este documento aplica a todas las HUs. Si una HU contradice algo aquí, gana este documento.

## 1. Decisiones

| Tema | Decisión |
|------|----------|
| Tenancy | Una base PostgreSQL compartida; toda fila de negocio lleva `tenant_id`. |
| Pertenencia | Un usuario puede pertenecer a varios tenants (`memberships`). |
| Login | Email + contraseña, global (sin subdominio ni slug de tenant). |
| Sesión | JWT de acceso de 15 min + refresh token opaco de 30 días, rotativo y hasheado en BD. |
| Tenant activo | Va en el claim `tid` del access token; se cambia con HU-005. |
| Roles | Por tenant. 3 roles de sistema no editables + roles personalizados. |
| Permisos | Catálogo fijo en código; los roles referencian claves de ese catálogo. |
| Superadmin | Flag global `users.is_platform_admin`, ajeno a los roles de tenant. |
| Contraseñas | Mínimo 12 caracteres, máximo 128, sin reglas de composición. Hash argon2id. |
| Correo | `@nestjs/mail` con transporte por env; en desarrollo, el enlace se escribe en el log. |
| Validación | Zod (Standard Schema) en `@Body({ schema })` y en variables de entorno. |
| Fechas | `timestamptz` en BD, ISO 8601 UTC en la API. |

## 2. Modelo de datos (Drizzle, `src/db/schema/`)

```txt
tenants
  id uuid pk
  name text not null
  status text not null default 'active'   -- 'active' | 'suspended'
  suspended_at timestamptz null
  created_at timestamptz not null default now()
  updated_at timestamptz not null default now()

branches
  id uuid pk
  tenant_id uuid not null references tenants(id) on delete cascade
  name text not null
  code citext not null
  is_default boolean not null default false
  status text not null default 'active'   -- 'active' | 'inactive'
  address text null
  city text null
  phone text null
  email citext null
  created_at, updated_at timestamptz not null
  unique (tenant_id, code)
  unique index (tenant_id) where is_default is true

users
  id uuid pk
  email citext not null unique
  password_hash text not null
  name text not null
  email_verified_at timestamptz null
  is_platform_admin boolean not null default false
  failed_login_attempts integer not null default 0
  locked_until timestamptz null
  last_tenant_id uuid null references tenants(id)
  created_at, updated_at timestamptz not null

memberships
  id uuid pk
  tenant_id uuid not null references tenants(id) on delete cascade
  user_id uuid not null references users(id) on delete cascade
  role_id uuid not null references roles(id) on delete restrict
  created_at, updated_at timestamptz not null
  unique (tenant_id, user_id)

roles
  id uuid pk
  tenant_id uuid not null references tenants(id) on delete cascade
  name citext not null
  description text null
  is_system boolean not null default false
  created_at, updated_at timestamptz not null
  unique (tenant_id, name)

role_permissions
  role_id uuid not null references roles(id) on delete cascade
  permission_key text not null            -- validada contra el catálogo de §3
  primary key (role_id, permission_key)

refresh_tokens
  id uuid pk
  user_id uuid not null references users(id) on delete cascade
  tenant_id uuid null references tenants(id) on delete cascade
  family_id uuid not null                 -- una sesión = una familia
  token_hash text not null unique         -- sha256 del token opaco
  expires_at timestamptz not null
  revoked_at timestamptz null
  replaced_by_id uuid null references refresh_tokens(id)
  user_agent text null
  ip inet null
  created_at timestamptz not null

invitations
  id uuid pk
  tenant_id uuid not null references tenants(id) on delete cascade
  email citext not null
  role_id uuid not null references roles(id) on delete restrict
  token_hash text not null unique
  invited_by_user_id uuid not null references users(id)
  expires_at timestamptz not null         -- 7 días
  accepted_at timestamptz null
  created_at timestamptz not null
  unique index (tenant_id, email) where accepted_at is null

one_time_tokens
  id uuid pk
  user_id uuid not null references users(id) on delete cascade
  type text not null                      -- 'email_verification' | 'password_reset'
  token_hash text not null unique
  expires_at timestamptz not null
  used_at timestamptz null
  created_at timestamptz not null
```

Índices obligatorios: `memberships(user_id)`, `memberships(tenant_id)`, `refresh_tokens(user_id, family_id)`, `one_time_tokens(user_id, type)`, `invitations(tenant_id)`.

Requiere `CREATE EXTENSION IF NOT EXISTS citext;` en la primera migración.

Reglas de integridad:

- `role_permissions.permission_key` se valida en la capa de servicio contra el catálogo; una clave desconocida es `400 VALIDATION_ERROR`.
- Un tenant siempre tiene al menos un miembro con el rol `owner` (ver HU-010).
- Al crear un tenant se siembran sus 3 roles de sistema con sus permisos (§3).

## 3. Catálogo de permisos y roles de sistema

Catálogo (constante `PERMISSIONS` en `src/auth/permissions.ts`, expuesto por HU-013):

| Clave | Significado |
|-------|-------------|
| `tenant.view` | Ver los datos del tenant activo |
| `tenant.manage` | Editar los datos del tenant |
| `members.view` | Ver miembros e invitaciones pendientes |
| `members.invite` | Invitar y cancelar invitaciones |
| `members.update_role` | Cambiar el rol de un miembro |
| `members.remove` | Quitar miembros del tenant |
| `roles.view` | Ver roles y catálogo de permisos |
| `roles.manage` | Crear, editar y borrar roles personalizados |
| `branches.view` | Ver las sucursales del tenant |
| `branches.manage` | Crear, editar y administrar sucursales |

Roles sembrados por tenant:

| Rol | `is_system` | Permisos |
|-----|-------------|----------|
| `owner` | sí | todos |
| `admin` | sí | `tenant.view`, `members.*`, `roles.*`, `branches.*` |
| `member` | sí | `tenant.view`, `members.view`, `roles.view`, `branches.view` |

Reglas: los roles de sistema no se editan ni se borran; el rol `owner` no se asigna por invitación ni por cambio de rol (solo lo obtiene quien registra el tenant). Promover a `owner` queda fuera de alcance.

## 4. Autenticación y sesiones

- **Access token**: JWT HS256 firmado con `JWT_SECRET`. Claims: `sub` (user id), `tid` (tenant activo), `sid` (id de la familia de refresh, es decir, la sesión), `iss`, `aud`, `iat`, `exp`. TTL 15 min (`JWT_ACCESS_TTL`).
- **Refresh token**: 32 bytes aleatorios en base64url, opaco, TTL 30 días. Solo se guarda `sha256(token)`. Cada refresh exitoso rota el token: el anterior queda `revoked_at` y `replaced_by_id` apunta al nuevo.
- **Reuso**: presentar un refresh ya rotado o revocado revoca toda la familia y responde `401 TOKEN_INVALID`.
- **Autorización**: el guard resuelve permisos por petición leyendo `memberships → roles → role_permissions`. No se cachean ni se meten en el JWT: un cambio de rol aplica al instante.
- **Tenant suspendido**: cualquier petición autenticada cuyo `tid` esté suspendido responde `403 TENANT_SUSPENDED`.
- **Membresía eliminada**: token con `tid` de una membresía que ya no existe responde `403 NOT_A_MEMBER`.
- **Aislamiento**: todo acceso a datos de negocio se filtra por el `tid` del token. Un id de otro tenant se comporta como inexistente (`404`), nunca `403`.

## 5. Convenciones de API

- Prefijo global `/api/v1`.
- JSON en camelCase; BD en snake_case.
- Error uniforme: `{ "statusCode": 403, "error": "FORBIDDEN", "message": "…" }`. `error` es un código estable; los clientes comparan contra él, no contra `message`.
- Códigos usados: `VALIDATION_ERROR` (400), `INVALID_CREDENTIALS` (401), `TOKEN_INVALID` (401, salvo en verificación de email que es 400), `TOKEN_EXPIRED` (401, salvo en verificación de email que es 400), `FORBIDDEN` (403), `EMAIL_NOT_VERIFIED` (403), `TENANT_SUSPENDED` (403), `NOT_A_MEMBER` (403), `NOT_FOUND` (404), `CONFLICT` (409), `ROLE_IN_USE` (409), `LAST_OWNER` (409), `ACCOUNT_LOCKED` (423), `RATE_LIMITED` (429).
- Paginación: `?page=1&limit=20` (máximo 100) → `{ "data": [...], "meta": { "page", "limit", "total", "totalPages" } }`.
- Validación de entrada con Zod; el primer error devuelve `400 VALIDATION_ERROR` con `message` legible y `details` con los campos.
- Rate limiting con `@nestjs/throttler` por IP y, donde aplique, por email.
- Respuestas que revelan existencia de cuentas (registro, forgot, resend) siguen las reglas de cada HU.

## 6. Stack y estructura

Dependencias nuevas: `drizzle-orm`, `drizzle-kit`, `pg`, `@nestjs/drizzle`, `zod`, `@nestjs/config`, `@nestjs/jwt`, `@node-rs/argon2`, `@nestjs/mail`, `@nestjs/throttler`, `@nestjs/swagger`.

```txt
src/
  db/schema/{tenants,users,memberships,roles,refresh-tokens,invitations,one-time-tokens}.ts
  auth/{auth.module.ts,auth.controller.ts,auth.service.ts,tokens.service.ts,permissions.ts,guards/*}
  tenants/{tenants.module.ts,tenants.controller.ts,tenants.service.ts,members/*,invitations/*}
  roles/{roles.module.ts,roles.controller.ts,roles.service.ts}
  mail/{mail.module.ts,templates/*}
  common/{errors.ts,pagination.ts,config.ts}
```

JWT: `@nestjs/jwt` basta para access tokens; los refresh son opacos y se validan contra BD. Si el equipo adopta `@nestjs/authentication`, mantiene los mismos contratos de esta spec.

## 7. Correo

- `MailService` con una sola operación: enviar plantilla + variables.
- Transporte configurable por env (`MAIL_TRANSPORT=file|smtp`). En `file` escribe los correos en `var/mail`; es el valor por defecto en desarrollo y tests. `SMTP_TLS_INSECURE=true` desactiva la validación TLS del SMTP, solo para desarrollo cuando un proxy o antivirus local la rompe; nunca en producción.
- Enlaces absolutos con `APP_URL`: `{APP_URL}/verificar-email?token=…`, `{APP_URL}/restablecer-password?token=…`, `{APP_URL}/invitaciones/{token}`.
- Los tokens de correo (verificación, reset, invitación) son de un solo uso, se guardan hasheados (sha256) y nunca se registran en logs salvo el enlace del transporte `log`.

## 8. Seguridad

- Contraseña: 12–128 caracteres; se rechazan las que aparezcan en una lista corta de contraseñas comunes (constante local, sin dependencia externa).
- Bloqueo: 5 intentos fallidos consecutivos → 15 minutos. Login correcto resetea el contador.
- Rate limits: login 10/min por IP y 5/min por email; registro 5/hora por IP; forgot 3/15min por email y 10/15min por IP; resend verificación 3/hora por email.
- Respuestas de login no distinguen email inexistente, contraseña incorrecta ni cuenta sin membresía: siempre `401 INVALID_CREDENTIALS`, salvo bloqueo (`423`) y email sin verificar (`403 EMAIL_NOT_VERIFIED`).
- Tokens de acceso y refresh nunca se escriben en logs.

## 9. Pruebas

- Unitarias (`*.spec.ts` junto al código) para reglas de negocio: rotación y reuso de refresh, bloqueo, selección de tenant, protección del último owner, validación de permisos.
- E2E (`test/*.e2e-spec.ts`) solo para los flujos completos de cada HU: registro→verificación→login, invitación→aceptación, y aislamiento entre dos tenants.
- Base de datos de test: PostgreSQL real vía `DATABASE_URL_TEST`; migraciones aplicadas antes de la suite. Sin mocks del repositorio en e2e.

## 10. Fuera de alcance

MFA/TOTP, SSO, auditoría, borrado de cuenta/tenant, facturación, subdominios, listado y revocación individual de sesiones, transferencia de propiedad, roles jerárquicos, permisos por recurso (ABAC), notificaciones in-app.
