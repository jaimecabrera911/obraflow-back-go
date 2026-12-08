# HU-011 — Ajustes del tenant

- **Módulo**: tenants
- **Prioridad**: media
- **Actor**: miembro con `tenant.view` / `tenant.manage`
- **Depende de**: HU-003

## Historia

Como propietario de la empresa quiero ver y editar el nombre de mi tenant para que la información que ve el equipo sea la correcta.

## Reglas de negocio

1. `GET /api/v1/tenants/current` (`tenant.view`) devuelve `id`, `name`, `status`, `createdAt` y el rol del solicitante.
2. `PATCH /api/v1/tenants/current` (`tenant.manage`) acepta solo `name` (2–120 caracteres, trim). Responde `200`.
3. El tenant se resuelve siempre del token; no hay `:id` en la URL. Un token de otro tenant edita el suyo, nunca el ajeno.
4. Tenant suspendido → `403 TENANT_SUSPENDED` en ambos endpoints.
5. No se puede renombrar a un nombre vacío ni solo espacios → `400 VALIDATION_ERROR`.
6. El nombre no es único: dos empresas pueden llamarse igual.

## Endpoints

`GET /api/v1/tenants/current` (`tenant.view`)

```json
{ "id": "uuid", "name": "ACME Construcciones", "status": "active", "createdAt": "…", "role": "owner" }
```

`PATCH /api/v1/tenants/current` (`tenant.manage`)

```json
{ "name": "ACME Construcciones S.A." }
```

`200`: mismo cuerpo que el `GET`.

## Criterios de aceptación

```gherkin
Escenario: ver tenant
  Dado un miembro con tenant.view
  Cuando consulta /tenants/current
  Entonces recibe los datos del tenant activo y su rol

Escenario: renombrar tenant
  Dado un miembro con tenant.manage
  Cuando cambia el nombre a "ACME Construcciones S.A."
  Entonces recibe 200 con el nombre nuevo
  Y los demás miembros ven el nombre nuevo en /auth/me

Escenario: nombre inválido
  Cuando envía un nombre de un solo carácter o solo espacios
  Entonces recibe 400 VALIDATION_ERROR

Escenario: sin permiso
  Dado un miembro con rol member (sin tenant.manage)
  Cuando intenta renombrar
  Entonces recibe 403 FORBIDDEN

Escenario: tenant suspendido
  Dado un tenant suspendido
  Cuando un miembro consulta /tenants/current
  Entonces recibe 403 TENANT_SUSPENDED

Escenario: aislamiento
  Dado un usuario miembro de ACME y Beta con Beta activo
  Cuando renombra
  Entonces cambia Beta y ACME queda intacto
```

## Fuera de alcance

Logo, dominio propio, zona horaria, moneda, borrado del tenant, transferencia de propiedad.

## Pruebas mínimas

- Unitarias: validación de nombre, resolución del tenant desde el token.
- E2E: renombrar con token de Beta y comprobar que ACME no cambió.
