# HU-014 — Roles personalizados

- **Módulo**: roles
- **Prioridad**: media
- **Actor**: miembro con `roles.manage`
- **Depende de**: HU-013

## Historia

Como administrador con `roles.manage` quiero crear y ajustar roles propios de mi empresa para dar exactamente los permisos que necesita cada puesto, sin tocar los roles de sistema.

## Reglas de negocio

1. `POST /api/v1/roles` crea un rol del tenant activo con nombre único (case-insensitive) y una lista de claves del catálogo. `is_system = false`.
2. `PATCH /api/v1/roles/:id` reemplaza nombre, descripción y el conjunto completo de permisos (no hace merge).
3. `DELETE /api/v1/roles/:id` borra solo si no está asignado a ninguna membresía; si lo está, `409 ROLE_IN_USE`.
4. Roles de sistema (`owner`, `admin`, `member`): editar o borrar → `403 FORBIDDEN`.
5. El rol de un miembro no se puede editar a sí mismo desde aquí: si `roles/:id` es el rol del usuario que hace la petición, `409 CONFLICT` (código `SELF_ROLE_EDIT`). Evita que un admin se quite `roles.manage` y deje el tenant sin administración.
6. Validaciones: nombre 2–50, único por tenant; descripción ≤ 200; `permissions` array no vacío de claves válidas, sin duplicados. Clave desconocida → `400 VALIDATION_ERROR`.
7. Los cambios aplican al instante: el guard resuelve permisos desde BD en cada petición (HU-015).
8. Los roles se consultan y mutan siempre con `tenant_id` del token: un `:id` de otro tenant es `404 NOT_FOUND`.
9. `roles.manage` incluye implícitamente poder ver roles y el catálogo.

## Endpoints

`POST /api/v1/roles` (`roles.manage`)

```json
{ "name": "Supervisor de obra", "description": "Consulta y edición limitada", "permissions": ["tenant.view", "members.view"] }
```

`201`: rol creado con `id`, `isSystem: false`, `permissions`.

`PATCH /api/v1/roles/:id` (`roles.manage`) → `200`, mismo cuerpo.

`DELETE /api/v1/roles/:id` (`roles.manage`) → `204`.

Errores: `400 VALIDATION_ERROR`, `403 FORBIDDEN`, `404 NOT_FOUND`, `409 CONFLICT` (nombre duplicado o `SELF_ROLE_EDIT`), `409 ROLE_IN_USE`.

## Criterios de aceptación

```gherkin
Escenario: crear rol
  Dado un miembro con roles.manage
  Cuando crea el rol "Supervisor de obra" con tenant.view y members.view
  Entonces recibe 201
  Y el rol aparece en GET /roles con isSystem false y esos dos permisos

Escenario: nombre duplicado
  Dado que ya existe un rol "Supervisor de obra" en el tenant
  Cuando se crea otro con el mismo nombre en distinta capitalización
  Entonces recibe 409 CONFLICT

Escenario: permiso inexistente
  Cuando crea un rol con el permiso "obras.delete"
  Entonces recibe 400 VALIDATION_ERROR

Escenario: editar rol personalizado
  Cuando cambia los permisos de "Supervisor de obra" a solo tenant.view
  Entonces recibe 200
  Y un miembro con ese rol pierde members.view en su siguiente petición

Escenario: editar rol de sistema
  Cuando intenta editar el rol admin
  Entonces recibe 403 FORBIDDEN

Escenario: borrar rol asignado
  Dado un rol personalizado asignado a un miembro
  Cuando se intenta borrar
  Entonces recibe 409 ROLE_IN_USE

Escenario: borrar rol sin uso
  Dado un rol personalizado sin miembros
  Cuando se borra
  Entonces recibe 204

Escenario: editar el propio rol
  Dado un admin cuyo rol es el que intenta editar
  Cuando envía el PATCH
  Entonces recibe 409 CONFLICT con error SELF_ROLE_EDIT

Escenario: rol de otro tenant
  Cuando envía un PATCH con el id de un rol de otro tenant
  Entonces recibe 404 NOT_FOUND
```

## Fuera de alcance

Duplicar roles, plantillas de roles, roles por proyecto/obra, permisos por recurso.

## Pruebas mínimas

- Unitarias: unicidad case-insensitive; validación del catálogo; protección de roles de sistema y del propio rol; `ROLE_IN_USE`.
- E2E: crear rol → asignarlo (HU-010) → el miembro afectado gana/pierde acceso de inmediato.
