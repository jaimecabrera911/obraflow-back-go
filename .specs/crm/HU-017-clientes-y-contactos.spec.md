# HU-017 — Clientes y contactos comerciales

- **Módulo**: crm
- **Prioridad**: alta
- **Actor**: miembro con `crm.clients.manage`
- **Depende de**: HU-003, HU-013, HU-016

## Historia

Como responsable comercial o administrador de ObraFlow quiero registrar y gestionar la cartera de clientes y sus personas de contacto vinculados a una sucursal del tenant, para mantener un directorio centralizado de empresas promotoras, contratistas y clientes particulares a quienes cotizamos y construimos obras.

## Reglas de negocio

1. Cada cliente pertenece a un único tenant (`tenant_id`). Todas las consultas se aíslan estrictamente por el tenant activo del token JWT.
2. **Vinculación con sucursal (`branch_id`)**:
   - Todo cliente se asocia a una sucursal operativa (`branch_id`).
   - Si en el request no se especifica `branchId`, se asigna automáticamente la sucursal predeterminada del tenant (`isDefault = true`).
   - Si se especifica un `branchId`, debe existir, pertenecer al mismo tenant y tener estado `'active'` (`400 VALIDATION_ERROR` si está inactiva o no existe).
3. Un cliente puede ser una empresa o persona natural. Requiere obligatoriamente `name` (2–150 caracteres).
4. Datos fiscales y de contacto opcionales: `taxId` (RUT, RFC, NIF o identificación fiscal), `email`, `phone`, `address`, `city` y `notes`.
5. El `taxId` no puede repetirse entre clientes activos del mismo tenant (`409 CONFLICT` con código `TAX_ID_ALREADY_EXISTS` si ya está en uso).
6. Un cliente tiene un listado de contactos asociados (`crm_contacts`). Cada contacto requiere `name` (2–120 caracteres) y opcionalmente `jobTitle`, `email`, `phone` y `isPrimary`.
7. Solo un contacto por cliente puede ser marcado como principal (`isPrimary = true`). Si se marca uno nuevo como principal, se desmarca automáticamente el anterior.
8. `GET /api/v1/crm/clients` lista los clientes con paginación (`page`, `limit`), filtro por `branchId`, filtro por `status` (`active` | `archived`), y búsqueda `search` (coincidencia parcial insensible a mayúsculas/minúsculas en `name`, `taxId` o `email`).
9. `GET /api/v1/crm/clients/:id` devuelve el detalle del cliente con los datos de su sucursal, su array de contactos y el conteo de tratos asociados. Si el id no existe o es de otro tenant → `404 NOT_FOUND`.
10. `PATCH /api/v1/crm/clients/:id` actualiza los datos del cliente (incluyendo cambio de `branchId` a otra sucursal activa).
11. `POST /api/v1/crm/clients/:id/contacts` agrega un contacto al cliente.
12. `DELETE /api/v1/crm/clients/:id/contacts/:contactId` elimina un contacto específico (`204`).
13. Permisos requeridos:
    - `crm.clients.view` para consultas (`GET`).
    - `crm.clients.manage` para mutaciones (`POST`, `PATCH`, `DELETE`).

## Endpoints

`GET /api/v1/crm/clients?branchId=&search=&status=&page=1&limit=20` (`crm.clients.view`) → `200`

```json
{
  "data": [
    {
      "id": "uuid",
      "branchId": "uuid",
      "branch": {
        "id": "uuid",
        "name": "Casa Matriz",
        "code": "MATRIZ"
      },
      "name": "Inversiones e Inmobiliaria Altavista S.A.",
      "taxId": "901.234.567-8",
      "email": "contacto@altavista.com",
      "phone": "+57 300 1234567",
      "city": "Bogotá",
      "status": "active",
      "primaryContact": {
        "id": "uuid",
        "name": "Carlos Mendoza",
        "jobTitle": "Director de Proyectos",
        "email": "cmendoza@altavista.com",
        "phone": "+57 310 9876543"
      },
      "dealsCount": 3,
      "createdAt": "2026-11-23T10:00:00.000Z"
    }
  ],
  "meta": {
    "page": 1,
    "limit": 20,
    "total": 1,
    "totalPages": 1
  }
}
```

`POST /api/v1/crm/clients` (`crm.clients.manage`)

```json
{
  "branchId": "uuid",
  "name": "Inversiones e Inmobiliaria Altavista S.A.",
  "taxId": "901.234.567-8",
  "email": "contacto@altavista.com",
  "phone": "+57 300 1234567",
  "address": "Calle 100 # 15-20",
  "city": "Bogotá",
  "notes": "Cliente corporativo de edificaciones comerciales",
  "contacts": [
    {
      "name": "Carlos Mendoza",
      "jobTitle": "Director de Proyectos",
      "email": "cmendoza@altavista.com",
      "phone": "+57 310 9876543",
      "isPrimary": true
    }
  ]
}
```

`201 Created`: devuelve el cliente creado con su sucursal y array de contactos.

`GET /api/v1/crm/clients/:id` (`crm.clients.view`) → `200`

`PATCH /api/v1/crm/clients/:id` (`crm.clients.manage`) → `200` con el cliente actualizado.

`POST /api/v1/crm/clients/:id/contacts` (`crm.clients.manage`) → `201` con el contacto creado.

`DELETE /api/v1/crm/clients/:id/contacts/:contactId` (`crm.clients.manage`) → `204`

## Criterios de aceptación

```gherkin
Escenario: crear cliente asociando sucursal por defecto
  Dado un miembro con permiso crm.clients.manage
  Cuando crea un cliente "Altavista S.A." sin especificar branchId
  Entonces recibe 201 Created
  Y el cliente queda vinculado a la sucursal predeterminada del tenant

Escenario: crear cliente con sucursal específica
  Dado una sucursal activa con código "SUC-NORTE"
  Cuando crea un cliente asignando el ID de dicha sucursal
  Entonces recibe 201 Created con el branchId correspondiente

Escenario: rechazar creación con sucursal inactiva o inexistente
  Dado una sucursal inactiva
  Cuando se intenta crear un cliente asignándole esa sucursal
  Entonces recibe 400 VALIDATION_ERROR con error BRANCH_INACTIVE

Escenario: taxId duplicado en el mismo tenant
  Dado que ya existe un cliente con taxId "901.234.567-8"
  Cuando se intenta registrar otro cliente con el mismo taxId
  Entonces recibe 409 CONFLICT con error TAX_ID_ALREADY_EXISTS

Escenario: listar clientes con filtro por sucursal y búsqueda
  Dado varios clientes registrados en distintas sucursales
  Cuando consulta /crm/clients con branchId y search "Altavista"
  Entonces recibe solo los clientes que coincidan y pertenezcan a esa sucursal

Escenario: aislamiento entre tenants
  Dado un cliente creado en el Tenant A
  Cuando un usuario del Tenant B intenta consultarlo por id
  Entonces recibe 404 NOT_FOUND

Escenario: usuario sin permiso
  Dado un usuario sin permiso crm.clients.manage
  Cuando intenta crear un cliente
  Entonces recibe 403 FORBIDDEN
```

## Fuera de alcance

Importación masiva de clientes en CSV/Excel, geolocalización en mapa, integración con sistemas fiscales externos (DIAN/SAT/AFIP).

## Pruebas mínimas

- Unitarias: validación Zod de formato de cliente y contacto; resolución de sucursal por defecto; unicidad de taxId dentro del tenant; lógica de único contacto principal.
- E2E: ciclo completo de creación de cliente con sucursal y contactos → actualización de datos → agregar segundo contacto como principal → listado con filtros de sucursal y búsqueda → aislamiento multitenant.
