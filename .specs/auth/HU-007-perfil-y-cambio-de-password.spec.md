# HU-007 — Perfil y cambio de contraseña

- **Módulo**: auth
- **Prioridad**: media
- **Actor**: usuario autenticado
- **Depende de**: HU-003

## Historia

Como usuario autenticado quiero ver mis datos, mi tenant y mis permisos, editar mi nombre y cambiar mi contraseña, para mantener mi cuenta al día sin ayuda de un admin.

## Reglas de negocio

1. `GET /api/v1/auth/me` devuelve usuario, tenant activo, rol y permisos del tenant activo, y todas las membresías. Es la fuente que usa el front para decidir qué pintar.
2. `PATCH /api/v1/auth/me` acepta solo `name` (2–120 caracteres). El email no se edita en esta tanda.
3. `POST /api/v1/auth/me/password` exige `currentPassword` y `newPassword`; valida la actual, aplica la política y rechaza que la nueva sea igual a la actual.
4. Cambio de contraseña exitoso → revoca todos los refresh tokens **excepto la familia de la sesión actual** (`sid` del access token). Responde `204`.
5. Si `currentPassword` no coincide → `400 VALIDATION_ERROR` (no `401`, para no cerrar la sesión por un error de formulario).
6. `GET /auth/me` con tenant suspendido responde `403 TENANT_SUSPENDED`; con membresía eliminada, `403 NOT_A_MEMBER`.

## Endpoints

`GET /api/v1/auth/me` (autenticado) → `200`

```json
{
  "user": { "id": "uuid", "name": "Ana Pérez", "email": "ana@acme.com", "isPlatformAdmin": false },
  "activeTenant": { "id": "uuid", "name": "ACME Construcciones", "role": { "id": "uuid", "name": "owner" }, "permissions": ["tenant.view", "…"] },
  "memberships": [{ "tenantId": "uuid", "tenantName": "ACME Construcciones", "roleName": "owner" }]
}
```

`PATCH /api/v1/auth/me` → `200` con `{ "user": { … } }`

`POST /api/v1/auth/me/password` → `204`

## Criterios de aceptación

```gherkin
Escenario: consultar perfil
  Dado un usuario autenticado
  Cuando consulta /auth/me
  Entonces recibe sus datos, el tenant activo, su rol y la lista de permisos
  Y recibe todas sus membresías

Escenario: editar nombre
  Cuando cambia su nombre a "Ana P. Gómez"
  Entonces recibe 200 con el nombre nuevo

Escenario: nombre inválido
  Cuando envía un nombre de 1 carácter
  Entonces recibe 400 VALIDATION_ERROR

Escenario: cambio de contraseña
  Dado un usuario autenticado con contraseña actual correcta
  Cuando cambia la contraseña
  Entonces recibe 204
  Y la sesión actual sigue funcionando
  Y las demás sesiones quedan cerradas
  Y puede iniciar sesión con la contraseña nueva

Escenario: contraseña actual incorrecta
  Cuando envía una currentPassword errónea
  Entonces recibe 400 VALIDATION_ERROR
  Y su sesión actual sigue abierta

Escenario: misma contraseña
  Cuando envía como nueva la misma contraseña actual
  Entonces recibe 400 VALIDATION_ERROR
```

## Fuera de alcance

Cambio de email, avatar, preferencias de idioma, borrado de cuenta, MFA.

## Pruebas mínimas

- Unitarias: revocación de sesiones salvo la actual; rechazo de contraseña repetida; forma de la respuesta de `/auth/me`.
- E2E: cambiar contraseña y comprobar que un refresh de otra sesión falla.
