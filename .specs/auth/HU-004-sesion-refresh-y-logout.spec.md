# HU-004 — Refresh y logout

- **Módulo**: auth
- **Prioridad**: alta
- **Actor**: usuario autenticado
- **Depende de**: HU-003

## Historia

Como usuario autenticado quiero renovar mi sesión sin volver a escribir la contraseña y poder cerrarla de verdad, para que un token robado no sirva para siempre.

## Reglas de negocio

1. `POST /api/v1/auth/refresh` recibe el refresh token, lo busca por `sha256`, y valida: existe, no revocado, no caducado, usuario verificado y membresía del `tenant_id` todavía activa con tenant activo.
2. Refresh válido → rota: el token actual queda `revoked_at` + `replaced_by_id`, se emite un par nuevo en la **misma familia** (`family_id`) y mismo tenant. Responde `200` con el mismo cuerpo que el login (sin `memberships` repetidas si el cliente ya las tiene; se incluyen igual).
3. Reuso: presentar un token ya rotado o revocado revoca **toda la familia** y responde `401 TOKEN_INVALID`. El usuario tendrá que volver a iniciar sesión.
4. `POST /api/v1/auth/logout` recibe el refresh token y revoca toda su familia. Responde `204` aunque el token ya estuviera revocado (idempotente).
5. Los tokens se guardan hasheados; nunca se devuelven en logs. TTL del refresh: 30 días.
6. Un access token caducado no se puede refrescar si la familia fue revocada: el guard responde `401 TOKEN_INVALID`.

## Endpoints

`POST /api/v1/auth/refresh` (público)

```json
{ "refreshToken": "opaco" }
```

`200`: igual que el login (`accessToken`, `refreshToken`, `expiresIn`, `activeTenant`, `memberships`).

`POST /api/v1/auth/logout` (público)

```json
{ "refreshToken": "opaco" }
```

`204`.

Errores: `401 TOKEN_INVALID`, `401 TOKEN_EXPIRED`, `403 TENANT_SUSPENDED`, `403 NOT_A_MEMBER`.

## Criterios de aceptación

```gherkin
Escenario: refresh exitoso
  Dado un usuario con una sesión activa
  Cuando envía su refresh token a refresh
  Entonces recibe 200 con un par nuevo
  Y el refresh anterior queda revocado y enlazado al nuevo
  Y el nuevo access token conserva el mismo tid

Escenario: reuso de refresh
  Dado un refresh ya rotado
  Cuando se vuelve a enviar a refresh
  Entonces recibe 401 TOKEN_INVALID
  Y todos los refresh de esa familia quedan revocados
  Y el refresh nuevo de esa familia deja de funcionar

Escenario: refresh caducado
  Dado un refresh con más de 30 días
  Cuando se envía a refresh
  Entonces recibe 401 TOKEN_EXPIRED

Escenario: logout
  Dado un usuario con sesión activa
  Cuando cierra sesión con su refresh token
  Entonces recibe 204
  Y ningún refresh de esa familia vuelve a funcionar

Escenario: logout repetido
  Cuando se cierra sesión dos veces con el mismo refresh
  Entonces ambas respuestas son 204

Escenario: membresía eliminada durante la sesión
  Dado un usuario al que le quitaron la membresía de su tenant activo
  Cuando intenta refrescar
  Entonces recibe 403 NOT_A_MEMBER
```

## Fuera de alcance

Listar sesiones, revocar una sesión concreta desde el perfil, refresh deslizante sin rotación.

## Pruebas mínimas

- Unitarias: rotación, detección de reuso y revocación de familia; refresh con membresía eliminada.
- E2E: login → refresh → el token viejo falla y mata la familia.
