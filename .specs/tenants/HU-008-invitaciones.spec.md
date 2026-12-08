# HU-008 — Invitar usuarios al tenant

- **Módulo**: tenants
- **Prioridad**: alta
- **Actor**: miembro con `members.invite`
- **Depende de**: HU-003, HU-013

## Historia

Como miembro con `members.invite` quiero invitar a un compañero por email con un rol concreto, para que se una a la empresa sin que yo tenga que crearle una contraseña.

## Reglas de negocio

1. `POST /api/v1/members/invitations` crea una invitación para el tenant activo con email, rol y token de un solo uso de 7 días.
2. El rol debe pertenecer al tenant activo y no ser `owner`. Rol inexistente o de otro tenant → `404 NOT_FOUND`; rol `owner` → `400 VALIDATION_ERROR`.
3. Si el email ya es miembro del tenant → `409 CONFLICT` (`ALREADY_MEMBER`). Si ya hay una invitación pendiente para ese email → `409 CONFLICT` (`INVITATION_PENDING`); no se reenvía automáticamente.
4. Se permite invitar emails que ya tienen cuenta en la plataforma; la respuesta no revela si existe.
5. El token se guarda hasheado y viaja solo en el enlace del correo: `{APP_URL}/invitaciones/{token}`.
6. Índice único parcial `(tenant_id, email) where accepted_at is null` para evitar duplicados bajo concurrencia.
7. Rate limit: 20 invitaciones por hora por tenant.
8. `GET /api/v1/members/invitations` lista las pendientes (`members.view`) con email, rol, quién invitó y fecha de expiración.
9. `DELETE /api/v1/members/invitations/:id` cancela (`members.invite`) → `204`. Una invitación de otro tenant es `404`.
10. Reinvitar tras cancelar o tras expirar es válido y genera token nuevo.

## Endpoints

`POST /api/v1/members/invitations` (`members.invite`)

```json
{ "email": "luis@acme.com", "roleId": "uuid" }
```

`201`: `{ "id": "uuid", "email": "luis@acme.com", "roleId": "uuid", "expiresAt": "…" }`

`GET /api/v1/members/invitations` (`members.view`) → `{ "data": [...] }`

`DELETE /api/v1/members/invitations/:id` (`members.invite`) → `204`

## Criterios de aceptación

```gherkin
Escenario: invitar
  Dado un miembro con members.invite y el rol "Supervisor de obra"
  Cuando invita a "luis@acme.com" con ese rol
  Entonces recibe 201 con la invitación
  Y Luis recibe un correo con enlace válido 7 días
  Y la invitación aparece en la lista de pendientes

Escenario: email ya miembro
  Dado que "luis@acme.com" ya pertenece al tenant
  Cuando se le invita
  Entonces recibe 409 CONFLICT con error ALREADY_MEMBER

Escenario: invitación pendiente duplicada
  Dado que ya hay una invitación pendiente para "luis@acme.com"
  Cuando se le vuelve a invitar
  Entonces recibe 409 CONFLICT con error INVITATION_PENDING

Escenario: rol owner
  Cuando se invita con el rol owner
  Entonces recibe 400 VALIDATION_ERROR

Escenario: rol de otro tenant
  Cuando se invita con el id de un rol de otro tenant
  Entonces recibe 404 NOT_FOUND

Escenario: cancelar invitación
  Dado un miembro con members.invite
  Cuando cancela una invitación pendiente
  Entonces recibe 204
  Y el enlace de esa invitación deja de funcionar

Escenario: sin permiso
  Dado un miembro sin members.invite
  Cuando intenta invitar
  Entonces recibe 403 FORBIDDEN
```

## Fuera de alcance

Invitaciones masivas por CSV, enlaces de invitación sin email, reenvío automático, invitaciones con caducidad configurable.

## Pruebas mínimas

- Unitarias: rechazo de owner, duplicados por email/miembro, expiración a 7 días, token hasheado.
- E2E: invitar → cancelar → el enlace cancelado responde `400 TOKEN_INVALID`; reinvitar genera token nuevo.
