# HU-009 — Aceptar invitación

- **Módulo**: tenants
- **Prioridad**: alta
- **Actor**: invitado
- **Depende de**: HU-008

## Historia

Como invitado quiero aceptar la invitación desde el enlace del correo para entrar a la empresa, creando mi cuenta si aún no tengo una.

## Reglas de negocio

1. `POST /api/v1/invitations/accept` es público y recibe `token` + opcionalmente `name` y `password`.
2. Validaciones del token: existe, no aceptado, no caducado (7 días), el rol sigue existiendo en el tenant, el tenant sigue activo. Fallos → `400 TOKEN_INVALID` o `400 TOKEN_EXPIRED`; tenant suspendido → `403 TENANT_SUSPENDED`.
3. **Email sin cuenta**: se exigen `name` y `password` (política §8). Se crea el usuario ya verificado (el token prueba el control del email), se crea la membresía con el rol invitado y se inicia sesión: `201` con el mismo cuerpo que el login.
4. **Email con cuenta**: se ignoran `name`/`password`; solo se añade la membresía con el rol invitado y se responde `200` con `{ "tenantId", "tenantName" }`. El usuario entra con su contraseña de siempre y su tenant activo **no** cambia automáticamente (`last_tenant_id` intacto).
5. En ambos casos la invitación queda `accepted_at` y el token deja de servir.
6. La membresía es única por `(tenant_id, user_id)`: si ya existía (invitación aceptada en paralelo), no se duplica y se responde igual.
7. Nunca se revela si el email tiene cuenta: el comportamiento se deduce de los campos enviados, y la respuesta de error es la misma.
8. Todo ocurre en una transacción: usuario + membresía + invitación aceptada.

## Endpoint

`POST /api/v1/invitations/accept` (público)

```json
{ "token": "…", "name": "Luis Soto", "password": "…" }
```

`201` (cuenta nueva): cuerpo de login (`accessToken`, `refreshToken`, `expiresIn`, `activeTenant`, `memberships`).

`200` (cuenta existente): `{ "tenantId": "uuid", "tenantName": "ACME Construcciones" }`

Errores: `400 VALIDATION_ERROR`, `400 TOKEN_INVALID`, `400 TOKEN_EXPIRED`, `403 TENANT_SUSPENDED`.

## Criterios de aceptación

```gherkin
Escenario: invitado sin cuenta
  Dado un token de invitación válido para "luis@acme.com" sin cuenta
  Cuando acepta con nombre y contraseña válidos
  Entonces recibe 201 con sesión iniciada
  Y su email queda verificado
  Y queda como miembro del tenant con el rol invitado
  Y el token de invitación queda consumido

Escenario: invitado con cuenta
  Dado un token válido para un email que ya tiene cuenta
  Cuando acepta enviando el token
  Entonces recibe 200 con el tenant
  Y se añade la membresía sin tocar su contraseña
  Y su tenant activo anterior no cambia

Escenario: falta contraseña para cuenta nueva
  Dado un email sin cuenta
  Cuando acepta sin password
  Entonces recibe 400 VALIDATION_ERROR

Escenario: token caducado
  Dado un token de invitación de hace más de 7 días
  Cuando se intenta aceptar
  Entonces recibe 400 TOKEN_EXPIRED

Escenario: token ya usado
  Cuando se intenta aceptar dos veces con el mismo token
  Entonces la segunda responde 400 TOKEN_INVALID

Escenario: tenant suspendido
  Cuando se acepta una invitación de un tenant suspendido
  Entonces recibe 403 TENANT_SUSPENDED

Escenario: aceptación concurrente
  Dado el mismo token usado en dos peticiones simultáneas
  Entonces solo una crea la membresía
  Y la otra responde 400 TOKEN_INVALID o 200 sin duplicar
```

## Fuera de alcance

Cambiar el rol al aceptar, invitaciones a varios tenants en un solo enlace, registro sin invitación desde el enlace.

## Pruebas mínimas

- Unitarias: ramas cuenta nueva/existente; token caducado/consumido; no duplicar membresía.
- E2E: invitar → aceptar → el usuario aparece en `/members` con el rol correcto y puede operar según sus permisos.
