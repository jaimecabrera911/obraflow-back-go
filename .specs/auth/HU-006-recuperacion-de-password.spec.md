# HU-006 — Recuperación de contraseña

- **Módulo**: auth
- **Prioridad**: alta
- **Actor**: usuario que olvidó su contraseña
- **Depende de**: HU-002

## Historia

Como usuario que olvidó su contraseña quiero restablecerla por email para recuperar el acceso sin depender de un administrador.

## Reglas de negocio

1. `POST /api/v1/auth/forgot-password` responde **siempre** `202` con mensaje genérico, exista o no la cuenta. Solo envía correo si el usuario existe y está verificado.
2. Token de reset: 32 bytes, un solo uso, TTL 1 hora, guardado hasheado. Emitir uno nuevo invalida los anteriores del mismo tipo.
3. Rate limit: 3 por 15 minutos por email y 10 por 15 minutos por IP.
4. `POST /api/v1/auth/reset-password` valida token y nueva contraseña (12–128). Si es válido: actualiza el hash, marca el token usado, revoca **todos** los refresh tokens del usuario, limpia `failed_login_attempts` y `locked_until`, y responde `200`.
5. Token inválido, usado o inexistente → `400 TOKEN_INVALID`; caducado → `400 TOKEN_EXPIRED`.
6. El reset no inicia sesión: el usuario vuelve a hacer login.
7. La nueva contraseña no puede ser igual a la actual: si el hash coincide, `400 VALIDATION_ERROR`.

## Endpoints

`POST /api/v1/auth/forgot-password` (público)

```json
{ "email": "ana@acme.com" }
```

`202`: `{ "message": "Si la cuenta existe, enviamos un correo con instrucciones." }`

`POST /api/v1/auth/reset-password` (público)

```json
{ "token": "…", "password": "nueva-contraseña-larga" }
```

`200`: `{ "reset": true }`

## Criterios de aceptación

```gherkin
Escenario: solicitud de reset
  Dado un usuario verificado
  Cuando pide recuperación con su email
  Entonces recibe 202
  Y recibe un correo con un enlace de reset válido 1 hora

Escenario: email desconocido
  Cuando pide recuperación con un email sin cuenta
  Entonces recibe 202 con el mismo mensaje
  Y no se envía ningún correo

Escenario: reset exitoso
  Dado un token de reset válido
  Cuando envía token y contraseña nueva válida
  Entonces recibe 200
  Y puede iniciar sesión con la contraseña nueva
  Y todas sus sesiones anteriores quedan cerradas

Escenario: token caducado
  Dado un token de reset emitido hace más de 1 hora
  Cuando lo usa
  Entonces recibe 400 TOKEN_EXPIRED

Escenario: token reutilizado
  Dado un token de reset ya usado
  Cuando lo usa de nuevo
  Entonces recibe 400 TOKEN_INVALID

Escenario: reset desbloquea la cuenta
  Dado un usuario bloqueado por intentos fallidos
  Cuando completa un reset válido
  Entonces puede iniciar sesión de inmediato

Escenario: misma contraseña
  Cuando envía una contraseña nueva idéntica a la actual
  Entonces recibe 400 VALIDATION_ERROR
```

## Fuera de alcance

Cambio de contraseña estando autenticado (HU-007), recuperación por SMS, preguntas de seguridad.

## Pruebas mínimas

- Unitarias: no filtra existencia de cuenta; revoca sesiones y limpia bloqueo; rechaza misma contraseña.
- E2E: forgot → reset → login con la nueva contraseña y refresh viejo inválido.
