# HU-016 — Sucursales del tenant

- **Módulo**: tenants (branches)
- **Prioridad**: alta
- **Actor**: miembro con permisos de sucursales (`branches.view`, `branches.manage`)
- **Depende de**: HU-001, HU-003, HU-013

## Historia

Como director general o administrador del tenant quiero registrar y gestionar las distintas sucursales u oficinas operativas de mi empresa constructora, para segmentar centros de costos, direcciones operativas y numerar proyectos y expedientes comerciales según la sede responsable.

## Reglas de negocio

1. Toda sucursal (`branches`) pertenece a un único tenant (`tenant_id`). Todas las consultas y mutaciones se aíslan por el tenant activo del token JWT (`tid`).
2. Tabla `branches`:
   - `id`: UUID (PK)
   - `tenantId`: UUID (FK a `tenants.id`, on delete cascade)
   - `name`: Text (2–120 caracteres, not null, ej: "Sede Centro - Matriz")
   - `code`: Citext (2–20 caracteres, alfanumérico, mayúsculas y guiones, not null, ej: "MATRIZ", "SUC-NORTE")
   - `isDefault`: Boolean (not null, default `false`)
   - `status`: Text (not null, `'active'` | `'inactive'`, default `'active'`)
   - `address`: Text opcional
   - `city`: Text opcional
   - `phone`: Text opcional
   - `email`: Citext opcional
   - `createdAt`, `updatedAt`: Timestamps con TZ
   - Restricciones:
     - `unique(tenant_id, code)`: el código no puede repetirse dentro del mismo tenant.
     - Unicidad condicional de la sucursal por defecto: exactamente una sucursal con `is_default = true` por tenant (`uniqueIndex('branches_tenant_default_unique').on(table.tenantId).where(sql\`\${table.isDefault} = true\`)`).
3. **Sucursal matriz por defecto al registrar tenant**:
   - Al registrar un nuevo tenant (HU-001), se crea automáticamente una sucursal inicial con:
     - `name`: `"Casa Matriz"`
     - `code`: `"MATRIZ"`
     - `isDefault`: `true`
     - `status`: `'active'`
4. **Protección de la sucursal por defecto**:
   - La sucursal con `isDefault = true` **no puede ser desactivada** (`status = 'inactive'`) → `409 CONFLICT` con código `CANNOT_DEACTIVATE_DEFAULT_BRANCH`.
   - La sucursal con `isDefault = true` **no puede ser eliminada** → `409 CONFLICT` con código `CANNOT_DELETE_DEFAULT_BRANCH`.
   - Para cambiar la sucursal principal, se debe promover otra sucursal activa mediante el endpoint `POST /api/v1/branches/:id/set-default`.
5. **Cambio de sucursal por defecto**:
   - `POST /api/v1/branches/:id/set-default` actualiza en una única transacción la sucursal actual por defecto a `isDefault = false` y la nueva sucursal a `isDefault = true`.
   - Solo una sucursal con `status = 'active'` puede ser marcada como por defecto. Si está inactiva → `400 VALIDATION_ERROR` (`BRANCH_INACTIVE`).
6. **Integridad referencial y eliminación**:
   - Si una sucursal tiene registros asociados (clientes, tratos, cotizaciones o proyectos en módulos posteriores), el intento de borrado físico `DELETE /api/v1/branches/:id` se rechaza con `409 CONFLICT` (`BRANCH_IN_USE`).
   - Si está en uso y ya no opera, el administrador debe cambiar su estado a `inactive` vía `PATCH /api/v1/branches/:id`.
   - Una sucursal con `status = 'inactive'` no puede asignarse a nuevos clientes, tratos u obras (`400 VALIDATION_ERROR` con código `BRANCH_INACTIVE`).
7. **Permisos y gobernanza**:
   - `branches.view`: consultar catálogo y detalles de sucursales (`GET`).
   - `branches.manage`: crear, editar, cambiar sucursal por defecto y eliminar (`POST`, `PATCH`, `DELETE`).
   - Catálogo de permisos en roles de sistema:
     - `owner`: `branches.view`, `branches.manage`
     - `admin`: `branches.view`, `branches.manage`
     - `member`: `branches.view`

## Endpoints

### 1. Listar sucursales
`GET /api/v1/branches?status=&search=&page=1&limit=20` (`branches.view`) → `200 OK`

Query params:
- `status`: `'active'` | `'inactive'` (opcional)
- `search`: coincidencia parcial insensible a mayúsculas/minúsculas en `name` o `code` (opcional)
- `page`, `limit`: paginación estándar

```json
{
  "data": [
    {
      "id": "b3f6a27e-8c31-4d1a-96e5-79a83d735012",
      "name": "Casa Matriz",
      "code": "MATRIZ",
      "isDefault": true,
      "status": "active",
      "address": "Av. Principal # 100",
      "city": "Bogotá",
      "phone": "+57 300 1234567",
      "email": "matriz@constructora.com",
      "createdAt": "2026-11-23T10:00:00.000Z",
      "updatedAt": "2026-11-23T10:00:00.000Z"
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

### 2. Crear sucursal
`POST /api/v1/branches` (`branches.manage`) → `201 Created`

```json
{
  "name": "Sucursal Regional Norte",
  "code": "SUC-NORTE",
  "address": "Calle 80 # 45-12",
  "city": "Barranquilla",
  "phone": "+57 315 9876543",
  "email": "norte@constructora.com"
}
```

Respuesta: `201 Created` con el objeto de la sucursal creada (`isDefault: false`, `status: 'active'`).

### 3. Obtener detalle de sucursal
`GET /api/v1/branches/:id` (`branches.view`) → `200 OK`
- Si no existe o pertenece a otro tenant → `404 NOT_FOUND`.

### 4. Actualizar sucursal
`PATCH /api/v1/branches/:id` (`branches.manage`) → `200 OK`

Acepta campos editables: `name`, `code`, `status`, `address`, `city`, `phone`, `email`.
- Si se intenta enviar `status: 'inactive'` sobre la sucursal con `isDefault = true` → `409 CONFLICT` (`CANNOT_DEACTIVATE_DEFAULT_BRANCH`).
- Si el nuevo `code` ya está ocupado por otra sucursal del tenant → `409 CONFLICT` (`BRANCH_CODE_ALREADY_EXISTS`).

### 5. Establecer sucursal por defecto
`POST /api/v1/branches/:id/set-default` (`branches.manage`) → `200 OK`
- Marca la sucursal indicada como `isDefault = true` y remueve el flag de la sucursal anterior.
- Si la sucursal indicada está inactiva → `400 VALIDATION_ERROR` (`BRANCH_INACTIVE`).

### 6. Eliminar sucursal
`DELETE /api/v1/branches/:id` (`branches.manage`) → `204 No Content`
- Si es la sucursal default → `409 CONFLICT` (`CANNOT_DELETE_DEFAULT_BRANCH`).
- Si tiene registros dependientes (clientes, tratos, proyectos) → `409 CONFLICT` (`BRANCH_IN_USE`).
- Si no existe o es de otro tenant → `404 NOT_FOUND`.

## Criterios de aceptación

```gherkin
Escenario: creación automática de sucursal matriz al crear tenant
  Dado que un usuario registra un nuevo tenant en HU-001
  Cuando el tenant se crea exitosamente
  Entonces se crea automáticamente una sucursal con code "MATRIZ", name "Casa Matriz" e isDefault true

Escenario: crear nueva sucursal con código único
  Dado un miembro con permiso branches.manage
  Cuando crea una sucursal con nombre "Sucursal Norte" y código "SUC-NORTE"
  Entonces recibe 201 Created con isDefault false y status active

Escenario: rechazar código de sucursal duplicado en el mismo tenant
  Dado que ya existe una sucursal con código "SUC-NORTE"
  Cuando se intenta registrar otra sucursal con código "SUC-NORTE"
  Entonces recibe 409 CONFLICT con error BRANCH_CODE_ALREADY_EXISTS

Escenario: promover sucursal como predeterminada
  Dado una sucursal secundaria activa
  Cuando se invoca POST /branches/:id/set-default
  Entonces recibe 200 OK
  Y la sucursal indicada queda con isDefault true
  Y la anterior sucursal predeterminada queda con isDefault false

Escenario: impedir desactivar o eliminar la sucursal por defecto
  Dado la sucursal con isDefault true
  Cuando se intenta cambiar su status a inactive
  Entonces recibe 409 CONFLICT con error CANNOT_DEACTIVATE_DEFAULT_BRANCH
  Cuando se intenta eliminar con DELETE
  Entonces recibe 409 CONFLICT con error CANNOT_DELETE_DEFAULT_BRANCH

Escenario: impedir eliminar sucursal en uso
  Dado una sucursal secundaria que tiene clientes o proyectos vinculados
  Cuando se intenta eliminar mediante DELETE
  Entonces recibe 409 CONFLICT con error BRANCH_IN_USE

Escenario: aislamiento multitenant
  Dado una sucursal perteneciente al Tenant A
  Cuando un usuario autenticado en el Tenant B intenta consultarla o editarla
  Entonces recibe 404 NOT_FOUND
```

## Fuera de alcance

- Configuración de horarios de atención o calendarios laborales por sucursal.
- Geocodificación automática de coordenadas GPS.
- Facturación electrónica independiente por sucursal.

## Pruebas mínimas

- Unitarias: validación Zod de nombres, códigos alfanuméricos y formatos de contacto; validación de unicidad de `code` dentro del tenant; garantía transaccional de cambio de sucursal `isDefault`.
- E2E: verificación de siembra de sucursal matriz en creación de tenant → alta de segunda sucursal → listado con filtros y búsqueda → promoción a default → protección de default contra borrado e inactivación → aislamiento entre dos tenants.
