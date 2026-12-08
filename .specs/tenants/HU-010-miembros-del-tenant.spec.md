# HU-010 — Gestionar miembros del tenant

- **Módulo**: tenants
- **Prioridad**: alta
- **Actor**: miembro con `members.view` / `members.update_role` / `members.remove`
- **Depende de**: HU-008

## Historia

Como administrador de la empresa quiero ver quién tiene acceso, cambiarle el rol o quitarlo, para mantener los permisos al día cuando la gente cambia de puesto o se va.

## Reglas de negocio

1. `GET /api/v1/members` (`members.view`) lista miembros del tenant activo con `userId`, `name`, `email`, `role` y `joinedAt`. Paginado (`page`, `limit`) y con `search` opcional sobre nombre y email.
2. `PATCH /api/v1/members/:userId` (`members.update_role`) cambia el rol dentro del tenant. El rol destino debe existir en el tenant (`404` si no) y no ser `owner` (`400`).
3. `DELETE /api/v1/members/:userId` (`members.remove`) quita la membresía. Si era el tenant activo del afectado, su siguiente refresh falla con `403 NOT_A_MEMBER` (HU-004).
4. **Protección del owner**: la membresía con rol `owner` no se modifica ni se elimina por estos endpoints → `409 LAST_OWNER`. Esto garantiza que un tenant siempre tenga propietario.
5. **Protección de auto-bloqueo**: nadie puede cambiarse el rol a sí mismo ni quitarse a sí mismo si su rol es `owner`; un no-owner sí puede salir del tenant (`DELETE` sobre su propio id) → `204`.
6. Cambiar el rol de otro miembro a `owner` no está permitido (la propiedad no se transfiere en esta tanda).
7. Aislamiento: `:userId` sin membresía en el tenant activo → `404 NOT_FOUND`, aunque el usuario exista en otro tenant.
8. `memberCount` de HU-013 refleja los cambios inmediatamente.
9. Operaciones idempotentes en lo razonable: quitar a alguien que ya no es miembro → `404`.

## Endpoints

`GET /api/v1/members?page=1&limit=20&search=ana` (`members.view`)

```json
{
  "data": [{ "userId": "uuid", "name": "Ana Pérez", "email": "ana@acme.com", "role": { "id": "uuid", "name": "owner" }, "joinedAt": "…" }],
  "meta": { "page": 1, "limit": 20, "total": 1, "totalPages": 1 }
}
```

`PATCH /api/v1/members/:userId` (`members.update_role`)

```json
{ "roleId": "uuid" }
```

`200` con el miembro actualizado.

`DELETE /api/v1/members/:userId` (`members.remove`) → `204`.

Errores: `400 VALIDATION_ERROR`, `403 FORBIDDEN`, `404 NOT_FOUND`, `409 LAST_OWNER`.

## Criterios de aceptación

```gherkin
Escenario: listar miembros
  Dado un miembro con members.view
  Cuando consulta /members
  Entonces recibe los miembros del tenant activo con su rol
  Y no aparecen miembros de otros tenants

Escenario: buscar miembros
  Cuando consulta /members?search=luis
  Entonces solo recibe miembros cuyo nombre o email contiene "luis"

Escenario: cambiar rol
  Dado un miembro con members.update_role
  Cuando cambia el rol de Luis de member a "Supervisor de obra"
  Entonces recibe 200
  Y Luis pierde y gana permisos en su siguiente petición

Escenario: asignar rol owner
  Cuando intenta cambiar el rol de Luis a owner
  Entonces recibe 400 VALIDATION_ERROR

Escenario: modificar al owner
  Cuando intenta cambiar el rol del owner del tenant
  Entonces recibe 409 LAST_OWNER

Escenario: quitar al owner
  Cuando intenta eliminar la membresía del owner
  Entonces recibe 409 LAST_OWNER

Escenario: quitar miembro
  Dado un miembro con members.remove
  Cuando quita a Luis del tenant
  Entonces recibe 204
  Y Luis ya no aparece en /members
  Y el refresh de Luis falla con 403 NOT_A_MEMBER

Escenario: salir del tenant
  Dado un miembro con rol member
  Cuando elimina su propia membresía
  Entonces recibe 204

Escenario: usuario de otro tenant
  Cuando intenta cambiar el rol de un usuario que no es miembro del tenant activo
  Entonces recibe 404 NOT_FOUND

Escenario: sin permiso
  Dado un miembro sin members.update_role
  Cuando intenta cambiar un rol
  Entonces recibe 403 FORBIDDEN
```

## Fuera de alcance

Transferir la propiedad, suspender a un miembro sin quitarlo, historial de cambios, invitaciones masivas, borrado del usuario de la plataforma.

## Pruebas mínimas

- Unitarias: protección del owner, auto-salida, rol de otro tenant → 404.
- E2E: cambiar rol → el afectado ve el cambio en `/auth/me`; quitar miembro → su refresh falla.
