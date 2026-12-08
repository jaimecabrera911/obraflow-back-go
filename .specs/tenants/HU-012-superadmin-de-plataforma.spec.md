# HU-012 — Superadmin de plataforma

- **Módulo**: tenants
- **Prioridad**: media
- **Actor**: superadmin (`is_platform_admin`)
- **Depende de**: HU-008, HU-009

## Historia

Como superadmin de ObraFlow quiero listar, crear, suspender y reactivar empresas para atender altas asistidas y cortar el acceso de clientes impagos o abusivos.

## Reglas de negocio

1. Los endpoints `/api/v1/platform/*` exigen `users.is_platform_admin = true` (PlatformAdminGuard). Un admin de tenant normal recibe `403 FORBIDDEN`.
2. Requieren sesión válida como cualquier endpoint: el superadmin también es miembro de al menos un tenant y su token lleva `tid`.
3. `GET /api/v1/platform/tenants?status=&search=&page=&limit=` lista todos los tenants con `id`, `name`, `status`, `memberCount`, `createdAt`.
4. `POST /api/v1/platform/tenants` crea tenant + roles de sistema e invita al `ownerEmail` con el rol `owner` (misma mecánica que HU-008, permitiendo `owner` solo por esta vía). Responde `201` con tenant e invitación.
5. `POST /api/v1/platform/tenants/:id/suspend` → `status = 'suspended'`, `suspended_at = now()`. Todos sus miembros quedan fuera en la siguiente petición (`403 TENANT_SUSPENDED`). Los refresh tokens no se borran: al reactivar, las sesiones siguen siendo válidas hasta su expiración.
6. `POST /api/v1/platform/tenants/:id/reactivate` → `status = 'active'`, `suspended_at = null`.
7. Un superadmin no puede suspender un tenant del que es miembro → `409 CONFLICT` (`SELF_TENANT_SUSPEND`), para no autobloquearse.
8. Suspender un tenant ya suspendido y reactivar uno activo son idempotentes (`200`).
9. `is_platform_admin` no se puede conceder por API en esta tanda; el primer superadmin se crea con un script de arranque.

## Bootstrap del primer superadmin

`src/scripts/create-platform-admin.ts`, ejecutado a mano con `PLATFORM_ADMIN_EMAIL` y `PLATFORM_ADMIN_PASSWORD` en el entorno: crea usuario verificado con `is_platform_admin = true` y, si no tiene membresías, un tenant propio con rol `owner`. No se expone por HTTP.

## Endpoints

`GET /api/v1/platform/tenants` → `{ "data": [...], "meta": { ... } }`

`POST /api/v1/platform/tenants`

```json
{ "name": "Constructora Beta", "ownerEmail": "owner@beta.com" }
```

`201`:

```json
{ "tenant": { "id": "uuid", "name": "Constructora Beta", "status": "active" }, "invitation": { "id": "uuid", "email": "owner@beta.com", "expiresAt": "…" } }
```

`POST /api/v1/platform/tenants/:id/suspend` → `200` con el tenant.

`POST /api/v1/platform/tenants/:id/reactivate` → `200` con el tenant.

Errores: `403 FORBIDDEN`, `404 NOT_FOUND`, `409 CONFLICT`.

## Criterios de aceptación

```gherkin
Escenario: listar tenants
  Dado un superadmin autenticado
  Cuando consulta /platform/tenants
  Entonces recibe todos los tenants con su estado y número de miembros
  Y puede filtrar por status y search

Escenario: crear tenant asistido
  Cuando crea "Constructora Beta" con ownerEmail "owner@beta.com"
  Entonces recibe 201
  Y el tenant existe con sus 3 roles de sistema
  Y owner@beta.com recibe una invitación con rol owner

Escenario: suspender tenant
  Dado un tenant activo del que el superadmin no es miembro
  Cuando lo suspende
  Entonces recibe 200 con status suspended
  Y un miembro de ese tenant recibe 403 TENANT_SUSPENDED en su siguiente petición

Escenario: reactivar tenant
  Dado un tenant suspendido
  Cuando lo reactiva
  Entonces recibe 200 con status active
  Y sus miembros vuelven a operar sin re-login

Escenario: suspender su propio tenant
  Dado un tenant del que el superadmin es miembro
  Cuando intenta suspenderlo
  Entonces recibe 409 CONFLICT con error SELF_TENANT_SUSPEND

Escenario: admin de tenant normal
  Dado un usuario owner de un tenant sin is_platform_admin
  Cuando llama a /platform/tenants
  Entonces recibe 403 FORBIDDEN

Escenario: suspendido idempotente
  Cuando suspende dos veces el mismo tenant
  Entonces ambas respuestas son 200
```

## Fuera de alcance

Panel web, planes y facturación, borrado de tenants, impersonación de usuarios, métricas de uso, concesión de `is_platform_admin` por API.

## Pruebas mínimas

- Unitarias: guard de plataforma; protección de tenant propio; idempotencia; suspensión bloquea guard.
- E2E: crear tenant asistido → aceptar invitación → suspender → miembro bloqueado → reactivar → miembro vuelve a operar.
