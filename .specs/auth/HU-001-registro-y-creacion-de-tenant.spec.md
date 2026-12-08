# HU-001 — Registro y creación de tenant

- **Módulo**: auth
- **Prioridad**: alta
- **Actor**: visitante
- **Depende de**: —

## Historia

Como visitante quiero crear una cuenta con mi empresa para empezar a usar ObraFlow sin depender de nadie, quedando como propietario (`owner`) del tenant creado.

## Reglas de negocio

1. `POST /api/v1/auth/register` crea, en una sola transacción: usuario, tenant, los 3 roles de sistema del tenant y la membresía `owner`. Si algo falla, no queda nada.
2. El email se normaliza (trim + minúsculas) y es único global.
3. Email ya registrado → `409 CONFLICT`. Es la única excepción a la respuesta genérica, porque en el registro el usuario ya conoce su propio email.
4. La contraseña cumple §8 de la arquitectura (12–128, sin composición, lista corta de comunes).
5. El usuario nace sin verificar; **no puede iniciar sesión** hasta verificar el email (HU-002).
6. Se emite un token de verificación de 24 h y se envía el correo. El token es de un solo uso y se guarda hasheado.
7. Rate limit: 5 registros por hora por IP.
8. El tenant nace `active`. No hay slug ni subdominio (decisión de arquitectura).

## Endpoint

`POST /api/v1/auth/register` (público)

```json
{ "name": "Ana Pérez", "email": "ana@acme.com", "password": "…", "tenantName": "ACME Construcciones" }
```

`201`:

```json
{ "userId": "uuid", "tenantId": "uuid" }
```

Errores: `400 VALIDATION_ERROR`, `409 CONFLICT`, `429 RATE_LIMITED`.

## Criterios de aceptación

```gherkin
Escenario: registro exitoso
  Dado un visitante con email "ana@acme.com" no registrado
  Cuando se registra con nombre, contraseña válida y tenant "ACME Construcciones"
  Entonces recibe 201 con userId y tenantId
  Y existe un tenant activo con 3 roles de sistema
  Y la membresía de Ana en ese tenant tiene el rol owner
  Y su email queda sin verificar
  Y recibe un correo con enlace de verificación válido 24 horas

Escenario: email duplicado
  Dado que "ana@acme.com" ya está registrado
  Cuando alguien se registra con ese email
  Entonces recibe 409 CONFLICT
  Y no se crea ningún tenant

Escenario: contraseña débil
  Cuando se registra con una contraseña de 11 caracteres
  Entonces recibe 400 VALIDATION_ERROR

Escenario: login antes de verificar
  Dado un usuario recién registrado sin verificar
  Cuando intenta iniciar sesión con sus credenciales correctas
  Entonces recibe 403 EMAIL_NOT_VERIFIED
```

## Fuera de alcance

Invitaciones en el registro, verificación por SMS, captcha, planes de pago, borrado del tenant.

## Pruebas mínimas

- Unitarias: transacción crea tenant + 3 roles + membresía `owner`; normalización de email; validación de contraseña.
- E2E: registro → filas esperadas en BD → login rechazado por email sin verificar.
