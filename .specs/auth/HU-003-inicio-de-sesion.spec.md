# HU-003 — Inicio de sesión

- **Módulo**: auth
- **Prioridad**: alta
- **Actor**: usuario verificado
- **Depende de**: HU-002

## Historia

Como usuario verificado quiero iniciar sesión con email y contraseña para entrar a mi empresa con mi rol y permisos, sin tener que elegir la empresa antes de autenticarme.

## Reglas de negocio

1. `POST /api/v1/auth/login` valida email + contraseña y devuelve access token, refresh token, tenant activo y lista de membresías.
2. Orden de comprobaciones: usuario existe → cuenta no bloqueada → email verificado → contraseña correcta → membresía activa → tenant activo. Los fallos de existencia o contraseña responden siempre `401 INVALID_CREDENTIALS` (sin distinguir cuál falló).
3. Email sin verificar → `403 EMAIL_NOT_VERIFIED`. Cuenta bloqueada → `423 ACCOUNT_LOCKED` con `retryAfter` en segundos. Sin ninguna membresía → `401 INVALID_CREDENTIALS` (no se revela el estado de la cuenta). Tenant suspendido → `403 TENANT_SUSPENDED`.
4. Bloqueo: 5 intentos fallidos consecutivos → `locked_until = now() + 15 min` y contador a 0. Login correcto resetea el contador y `locked_until`.
5. Tenant activo: si `users.last_tenant_id` sigue siendo una membresía válida y el tenant está activo, se usa ese; si no, la membresía más antigua.
6. Se crea un refresh token nuevo (nueva familia de sesión) y se actualiza `last_tenant_id`.
7. Rate limit: 10/min por IP y 5/min por email.
8. La respuesta incluye las membresías (`tenantId`, `tenantName`, `roleId`, `roleName`) para que el cliente pinte el selector, y el rol/permisos del tenant activo para que pinte la UI.

## Endpoint

`POST /api/v1/auth/login` (público)

```json
{ "email": "ana@acme.com", "password": "…" }
```

`200`:

```json
{
  "accessToken": "jwt",
  "refreshToken": "opaco",
  "expiresIn": 900,
  "activeTenant": { "id": "uuid", "name": "ACME Construcciones", "role": "owner", "permissions": ["tenant.view", "…"] },
  "memberships": [{ "tenantId": "uuid", "tenantName": "ACME Construcciones", "roleId": "uuid", "roleName": "owner" }]
}
```

## Criterios de aceptación

```gherkin
Escenario: login exitoso
  Dado un usuario verificado con membresía activa
  Cuando inicia sesión con sus credenciales
  Entonces recibe 200 con accessToken, refreshToken y sus membresías
  Y el access token lleva el claim tid del tenant activo
  Y se guarda un refresh token hasheado de 30 días

Escenario: credenciales incorrectas
  Cuando inicia sesión con contraseña incorrecta
  Entonces recibe 401 INVALID_CREDENTIALS
  Y el contador de intentos fallidos sube en 1

Escenario: bloqueo por intentos
  Dado un usuario con 5 intentos fallidos consecutivos
  Cuando intenta iniciar sesión
  Entonces recibe 423 ACCOUNT_LOCKED con retryAfter
  Y aunque use la contraseña correcta sigue bloqueado hasta que pasen 15 minutos

Escenario: login correcto tras intentos fallidos
  Dado un usuario con 3 intentos fallidos y sin bloqueo
  Cuando inicia sesión correctamente
  Entonces recibe 200
  Y el contador de intentos fallidos vuelve a 0

Escenario: email sin verificar
  Cuando un usuario sin verificar inicia sesión correctamente
  Entonces recibe 403 EMAIL_NOT_VERIFIED

Escenario: tenant suspendido
  Dado un usuario cuya única membresía es de un tenant suspendido
  Cuando inicia sesión
  Entonces recibe 403 TENANT_SUSPENDED

Escenario: usuario con varios tenants
  Dado un usuario con membresías en dos tenants y last_tenant_id apuntando al segundo
  Cuando inicia sesión
  Entonces el tenant activo es el segundo
  Y la respuesta lista ambos tenants

Escenario: rate limit
  Cuando se superan 10 intentos por minuto desde la misma IP
  Entonces recibe 429 RATE_LIMITED
```

## Fuera de alcance

Login con magic link, MFA, SSO, recordar dispositivo, login por tenant explícito.

## Pruebas mínimas

- Unitarias: selección de tenant activo (last válido, last inválido, sin membresías); bloqueo a los 5 fallos; reseteo del contador.
- E2E: login correcto devuelve tokens usables en `GET /auth/me`; bloqueo tras 5 fallos.
