# HU-005 — Cambio de tenant activo

- **Módulo**: auth
- **Prioridad**: alta
- **Actor**: usuario con más de un tenant
- **Depende de**: HU-003, HU-004

## Historia

Como usuario que pertenece a varias empresas quiero cambiar de tenant sin volver a iniciar sesión, para trabajar en cada una con sus propios roles y datos.

## Reglas de negocio

1. `POST /api/v1/auth/switch-tenant` requiere access token válido. El `tenantId` del cuerpo debe corresponder a una membresía del usuario; si no, `403 NOT_A_MEMBER`.
2. El tenant destino debe estar `active`; si está suspendido, `403 TENANT_SUSPENDED`.
3. Éxito → se revoca el refresh token actual (`sid`) y se emite un par nuevo con `tid` del destino, en una **familia nueva** (no se puede volver al tenant anterior con el refresh viejo). Se actualiza `users.last_tenant_id`.
4. La respuesta es idéntica a la del login, con el tenant activo y sus permisos ya resueltos.
5. Cambiar al mismo tenant que ya está activo es válido y también rota el par.
6. El endpoint no concede permisos nuevos: los permisos del destino son los de su rol allí.

## Endpoint

`POST /api/v1/auth/switch-tenant` (autenticado)

```json
{ "tenantId": "uuid" }
```

`200`: mismo cuerpo que `POST /auth/login`.

Errores: `401 TOKEN_INVALID`, `403 NOT_A_MEMBER`, `403 TENANT_SUSPENDED`.

## Criterios de aceptación

```gherkin
Escenario: cambio exitoso
  Dado un usuario miembro de ACME y de Beta, con ACME activo
  Cuando cambia al tenant Beta
  Entonces recibe 200 con access y refresh nuevos
  Y el claim tid del access token es Beta
  Y los permisos corresponden a su rol en Beta
  Y su last_tenant_id queda en Beta

Escenario: tenant ajeno
  Dado un tenant donde el usuario no tiene membresía
  Cuando intenta cambiar a ese tenant
  Entonces recibe 403 NOT_A_MEMBER

Escenario: tenant suspendido
  Cuando intenta cambiar a un tenant suspendido donde sí es miembro
  Entonces recibe 403 TENANT_SUSPENDED

Escenario: refresh anterior inutilizado
  Dado un cambio de tenant exitoso
  Cuando usa el refresh token anterior en refresh
  Entonces recibe 401 TOKEN_INVALID

Escenario: siguiente login recuerda el tenant
  Dado un usuario que cambió a Beta
  Cuando cierra sesión y vuelve a entrar
  Entonces el tenant activo es Beta
```

## Fuera de alcance

Selector de tenant antes del login, subdominios, tokens con varios tenants a la vez.

## Pruebas mínimas

- Unitarias: validación de membresía, revocación del refresh anterior, actualización de `last_tenant_id`.
- E2E: dos tenants, cambio, verificar que `GET /auth/me` refleja el nuevo rol y que los datos del tenant anterior dejan de ser visibles.
