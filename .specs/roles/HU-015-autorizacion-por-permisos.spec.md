# HU-015 — Autorización por permisos y aislamiento de tenant

- **Módulo**: roles
- **Prioridad**: alta
- **Actor**: sistema (transversal a todos los endpoints)
- **Depende de**: HU-013

## Historia

Como responsable del producto quiero que toda ruta protegida exija un permiso concreto y que ningún dato de un tenant sea accesible desde otro, para que los permisos y el aislamiento no dependan de que cada endpoint se acuerde de comprobarlos.

## Reglas de negocio

1. Dos guards globales, en este orden: `JwtAuthGuard` (valida firma, `exp`, `iss`, `aud`, usuario verificado) y `PermissionsGuard` (exige los permisos declarados).
2. Rutas públicas se marcan con `@Public()` (registro, login, refresh, logout, verificación, forgot/reset, aceptar invitación). Todo lo demás exige token.
3. Cada handler declara `@RequirePermissions('members.invite')` (uno o varios, todos obligatorios). Handler sin declaración y sin `@Public()` → falla al arrancar la app (fail-closed), no en tiempo de petición.
4. Resolución de permisos por petición: `memberships(user_id, tenant_id=tid) → roles → role_permissions`. Sin caché. Si la membresía no existe → `403 NOT_A_MEMBER`.
5. Si `tenants.status = 'suspended'` para el `tid` → `403 TENANT_SUSPENDED` antes de mirar permisos.
6. `is_platform_admin` no concede permisos de tenant: solo habilita `/platform/*` (HU-012), que no pasan por `PermissionsGuard` sino por `PlatformAdminGuard`.
7. Aislamiento: ningún repositorio/servicio acepta `tenantId` desde el body o query; siempre se toma del token (`req.auth.tenantId`). Un `:id` de otro tenant produce `404 NOT_FOUND`.
8. `PermissionsGuard` responde `403 FORBIDDEN` sin indicar qué permiso falta en producción; en desarrollo puede incluir `required` en `details`.
9. El access token no lleva permisos: un cambio de rol o de permisos aplica en la siguiente petición, sin re-login.

## Estructura

```txt
src/auth/guards/jwt-auth.guard.ts        // verifica JWT, carga req.auth = { userId, tenantId, sessionId }
src/auth/guards/permissions.guard.ts     // resuelve permisos y compara con @RequirePermissions
src/auth/guards/platform-admin.guard.ts  // exige users.is_platform_admin
src/auth/decorators/{public,require-permissions,current-auth}.ts
```

`req.auth`: `{ userId, tenantId, sessionId, permissions: Set<string> }`, construido por el guard en una sola consulta con join.

## Criterios de aceptación

```gherkin
Escenario: ruta sin token
  Cuando se llama a un endpoint protegido sin Authorization
  Entonces recibe 401 TOKEN_INVALID

Escenario: token manipulado o caducado
  Cuando se envía un JWT con firma inválida o expirado
  Entonces recibe 401 TOKEN_INVALID o 401 TOKEN_EXPIRED

Escenario: permiso faltante
  Dado un miembro con rol member
  Cuando llama a POST /members/invitations
  Entonces recibe 403 FORBIDDEN
  Y no se crea ninguna invitación

Escenario: permiso presente
  Dado un miembro con members.invite
  Cuando invita a alguien
  Entonces la petición pasa el guard

Escenario: cambio de permisos inmediato
  Dado un admin con roles.manage
  Cuando otro owner le cambia el rol a member
  Entonces su siguiente petición a /roles responde 403 FORBIDDEN
  Y su token sigue siendo válido (no se le obliga a re-login)

Escenario: aislamiento entre tenants
  Dado un usuario miembro de ACME y Beta, con ACME activo
  Cuando pide GET /members/:id con un id de Beta
  Entonces recibe 404 NOT_FOUND

Escenario: tenant suspendido
  Dado un usuario con token válido de un tenant suspendido
  Cuando llama a cualquier endpoint protegido
  Entonces recibe 403 TENANT_SUSPENDED

Escenario: handler sin declaración
  Dado un handler sin @Public() ni @RequirePermissions
  Cuando arranca la aplicación
  Entonces el arranque falla indicando el handler

Escenario: superadmin sin permisos de tenant
  Dado un usuario con isPlatformAdmin pero sin membresía en ACME
  Cuando intenta GET /members con un token de otro tenant
  Entonces no obtiene datos de ACME
```

## Fuera de alcance

Permisos por recurso (ABAC), caché de permisos, tokens con permisos embebidos, scopes OAuth.

## Pruebas mínimas

- Unitarias: `PermissionsGuard` con/sin permiso, membresía eliminada, tenant suspendido.
- E2E obligatorio: dos tenants con datos, comprobar 404 cruzado; cambio de rol aplicado al instante; arranque falla con un handler sin declaración (test de la validación de arranque).
