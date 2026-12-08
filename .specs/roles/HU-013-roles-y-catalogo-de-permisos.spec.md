# HU-013 — Roles y catálogo de permisos

- **Módulo**: roles
- **Prioridad**: alta
- **Actor**: miembro con `roles.view`
- **Depende de**: HU-003

## Historia

Como miembro con `roles.view` quiero ver los roles de mi empresa y el catálogo de permisos disponibles, para saber qué puede hacer cada rol antes de asignarlo.

## Reglas de negocio

1. El catálogo de permisos es una constante en código (`PERMISSIONS`, §3 de arquitectura) y se expone tal cual. No hay tabla de permisos.
2. `GET /api/v1/permissions` devuelve las 8 claves con su descripción, agrupadas por módulo (`tenant`, `members`, `roles`).
3. `GET /api/v1/roles` devuelve los roles **del tenant activo** (los 3 de sistema + los personalizados), cada uno con sus permisos y `memberCount`.
4. Ambos endpoints requieren `roles.view` o `roles.manage` (quien puede gestionar roles puede verlos, HU-014). Un token de otro tenant no ve roles ajenos.
5. El orden es: roles de sistema primero (owner, admin, member) y luego personalizados por nombre.
6. `memberCount` se calcula con un `count` agregado, no con una consulta por rol.

## Endpoints

`GET /api/v1/permissions` → `200`

```json
{
  "data": [
    { "group": "tenant", "permissions": [{ "key": "tenant.view", "description": "Ver los datos del tenant" }] },
    { "group": "members", "permissions": [ … ] },
    { "group": "roles", "permissions": [ … ] }
  ]
}
```

`GET /api/v1/roles` → `200`

```json
{
  "data": [
    { "id": "uuid", "name": "owner", "description": null, "isSystem": true, "memberCount": 1, "permissions": ["tenant.view", "…"] }
  ]
}
```

Sin paginación: un tenant tiene pocos roles.

## Criterios de aceptación

```gherkin
Escenario: ver catálogo
  Dado un miembro con roles.view
  Cuando consulta /permissions
  Entonces recibe las 8 claves agrupadas por módulo

Escenario: ver roles del tenant
  Dado un tenant recién creado
  Cuando un miembro con roles.view consulta /roles
  Entonces recibe owner, admin y member marcados como isSystem
  Y cada uno trae sus permisos
  Y memberCount refleja los miembros actuales

Escenario: sin permiso
  Dado un miembro cuyo rol no tiene roles.view
  Cuando consulta /roles
  Entonces recibe 403 FORBIDDEN

Escenario: aislamiento entre tenants
  Dado un usuario miembro de ACME y Beta
  Cuando consulta /roles con ACME activo
  Entonces solo ve los roles de ACME
```

## Fuera de alcance

Editar permisos del catálogo, roles globales compartidos entre tenants, jerarquía de roles.

## Pruebas mínimas

- Unitarias: agrupación del catálogo; orden de roles; cálculo de `memberCount`.
- E2E: `/roles` con tokens de dos tenants devuelve conjuntos distintos.
