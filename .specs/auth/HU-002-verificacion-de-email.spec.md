# HU-002 — Verificación de email

- **Módulo**: auth
- **Prioridad**: alta
- **Actor**: usuario registrado
- **Depende de**: HU-001

## Historia

Como usuario registrado quiero verificar mi email para poder iniciar sesión y demostrar que la cuenta es mía.

## Reglas de negocio

1. `POST /api/v1/auth/verify-email` consume el token, marca `email_verified_at` y deja el token `used_at`. Todo en una transacción.
2. Token válido: existe, no usado, no caducado. Si ya se usó o no existe → `400 TOKEN_INVALID`. Si caducó → `400 TOKEN_EXPIRED`.
3. Token caducado: el usuario debe pedir uno nuevo con el reenvío.
4. `POST /api/v1/auth/resend-verification` responde **siempre** `202` con cuerpo genérico, exista o no la cuenta, y esté o no verificada. No se envía correo si la cuenta ya está verificada.
5. Reenvío: token de 24 h, un solo uso, invalida los tokens anteriores del mismo tipo; cooldown de 5 minutos entre envíos y máximo 3 por hora por email.
6. Los tokens se guardan hasheados (sha256). El token en claro solo viaja en el enlace del correo.

## Endpoints

`POST /api/v1/auth/verify-email` (público)

```json
{ "token": "…" }
```

`200`: `{ "verified": true }`

`POST /api/v1/auth/resend-verification` (público)

```json
{ "email": "ana@acme.com" }
```

`202`: `{ "message": "Si la cuenta existe y no está verificada, enviamos un correo." }`

## Criterios de aceptación

```gherkin
Escenario: verificación exitosa
  Dado un usuario sin verificar con un token válido
  Cuando envía el token a verify-email
  Entonces recibe 200
  Y su email queda verificado
  Y puede iniciar sesión

Escenario: token caducado
  Dado un token emitido hace más de 24 horas
  Cuando se intenta verificar
  Entonces recibe 400 TOKEN_EXPIRED

Escenario: token reutilizado
  Dado un token ya consumido
  Cuando se intenta verificar de nuevo
  Entonces recibe 400 TOKEN_INVALID

Escenario: reenvío sin revelar cuentas
  Dado un email sin cuenta registrada
  Cuando pide reenvío de verificación
  Entonces recibe 202 con el mensaje genérico
  Y no se envía ningún correo

Escenario: reenvío demasiado seguido
  Dado un usuario que pidió reenvío hace 2 minutos
  Cuando vuelve a pedirlo
  Entonces recibe 429 RATE_LIMITED
```

## Fuera de alcance

Verificación por SMS, cambio de email, bloqueo de funcionalidades más allá del login.

## Pruebas mínimas

- Unitarias: token caducado, usado, inexistente; el reenvío no crea token si ya está verificado.
- E2E: registro → verificación → login exitoso; y reenvío con email desconocido responde 202 sin correo.
