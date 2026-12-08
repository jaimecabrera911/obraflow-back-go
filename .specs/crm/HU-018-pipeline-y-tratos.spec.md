# HU-018 — Pipeline comercial y tratos / oportunidades

- **Módulo**: crm
- **Prioridad**: alta
- **Actor**: miembro con `crm.deals.manage`
- **Depende de**: HU-013, HU-016, HU-017

## Historia

Como gerente comercial o vendedor quiero registrar tratos u oportunidades de construcción vinculadas a clientes y sucursales, y moverlas a través de las etapas del pipeline, para controlar el embudo de ventas y pronosticar el cierre de nuevas obras por sede.

## Reglas de negocio

1. Cada trato (`crm_deals`) pertenece a un tenant y se asocia a un cliente existente (`clientId`). Si el cliente no existe o pertenece a otro tenant → `400 VALIDATION_ERROR` o `404 NOT_FOUND`.
2. **Vinculación con sucursal (`branch_id`)**:
   - Todo trato está vinculado a una sucursal del tenant (`branch_id`).
   - Si no se envía `branchId`, hereda automáticamente el `branchId` del cliente asociado.
   - Si se envía explícitamente, debe pertenecer al tenant y tener `status = 'active'`.
3. Etapas estándar del pipeline de construcción:
   - `prospecting` (Prospección / Contacto inicial)
   - `site_visit` (Visita a terreno / Levantamiento técnico)
   - `budgeting` (Elaboración de presupuesto)
   - `proposal_sent` (Propuesta económica enviada)
   - `negotiation` (Negociación)
   - `won` (Ganada / Adjudicada)
   - `lost` (Perdida / Descartada)
4. Campos de un trato:
   - `title`: nombre descriptivo de la oportunidad (2–150 caracteres, ej: "Construcción Bodega Parque Industrial").
   - `clientId`: UUID del cliente.
   - `branchId`: UUID de la sucursal responsable.
   - `stage`: una de las etapas válidas (por defecto `prospecting`).
   - `currency`: código ISO de moneda (3 caracteres, ej: "USD", "COP", "MXN", por defecto "USD").
   - `estimatedValue`: entero en centavos (ej: $150,000.00 = 15000000).
   - `expectedCloseDate`: fecha estimada de cierre (ISO 8601 UTC).
   - `assignedUserId`: UUID de un miembro del tenant como responsable comercial (opcional).
   - `notes`: notas internas sobre el proyecto o requerimientos del cliente.
5. Si un trato se mueve a la etapa `lost`, se exige obligatoriamente un motivo en `lostReason` (mínimo 5 caracteres).
6. `GET /api/v1/crm/deals` lista los tratos con soporte de filtros: `branchId`, `stage`, `clientId`, `assignedUserId`, `search` (en título), ordenación y paginación.
7. `GET /api/v1/crm/deals/kanban` devuelve los tratos agrupados por cada una de las etapas (filtrable opcionalmente por `branchId`) con el conteo de tratos y la sumatoria del valor estimado por etapa para alimentar la vista Kanban del frontend.
8. `PATCH /api/v1/crm/deals/:id` actualiza datos del trato o etapa.
9. Permisos requeridos:
   - `crm.deals.view` para consultas (`GET`).
   - `crm.deals.manage` para crear, editar y mover etapas (`POST`, `PATCH`).

## Endpoints

`GET /api/v1/crm/deals?branchId=&stage=&clientId=&assignedUserId=&search=&page=1&limit=20` (`crm.deals.view`) → `200`

`GET /api/v1/crm/deals/kanban?branchId=` (`crm.deals.view`) → `200`

```json
{
  "stages": [
    {
      "key": "prospecting",
      "name": "Prospección",
      "count": 2,
      "totalEstimatedValue": 50000000,
      "deals": [...]
    },
    {
      "key": "site_visit",
      "name": "Visita a terreno",
      "count": 1,
      "totalEstimatedValue": 120000000,
      "deals": [...]
    }
  ]
}
```

`POST /api/v1/crm/deals` (`crm.deals.manage`)

```json
{
  "clientId": "uuid",
  "branchId": "uuid",
  "title": "Construcción Edificio Mirador",
  "stage": "prospecting",
  "currency": "USD",
  "estimatedValue": 250000000,
  "expectedCloseDate": "2026-12-31T00:00:00.000Z",
  "assignedUserId": "uuid",
  "notes": "Cliente solicita cotización llave en mano con estructura metálica."
}
```

`201 Created`: devuelve el trato creado.

`GET /api/v1/crm/deals/:id` (`crm.deals.view`) → `200`

`PATCH /api/v1/crm/deals/:id` (`crm.deals.manage`) → `200`

`POST /api/v1/crm/deals/:id/stage` (`crm.deals.manage`)

```json
{
  "stage": "lost",
  "lostReason": "Cliente descartó el proyecto por presupuesto insuficiente"
}
```

`200 OK` con el trato actualizado.

## Criterios de aceptación

```gherkin
Escenario: crear oportunidad comercial heredando sucursal del cliente
  Dado un miembro con crm.deals.manage y un cliente registrado en la sucursal "SUC-NORTE"
  Cuando crea un trato sin especificar branchId
  Entonces recibe 201 Created
  Y el trato se asocia automáticamente a la sucursal del cliente
  Y el trato aparece en la etapa prospecting por defecto

Escenario: crear trato con sucursal específica
  Dado un cliente y una sucursal activa
  Cuando crea el trato indicando explícitamente el branchId
  Entonces recibe 201 Created con dicho branchId

Escenario: mover trato a perdida sin motivo
  Dado un trato en etapa negotiation
  Cuando intenta cambiar la etapa a lost sin enviar lostReason
  Entonces recibe 400 VALIDATION_ERROR

Escenario: mover trato a perdida con motivo
  Dado un trato en negociación
  Cuando cambia la etapa a lost indicando el motivo "Presupuesto fuera de alcance"
  Entonces recibe 200 OK con stage lost y el motivo registrado

Escenario: consulta agrupada kanban con filtro de sucursal
  Dado tratos distribuidos en varias etapas y sucursales
  Cuando consulta /crm/deals/kanban?branchId=...
  Entonces recibe solo los tratos de dicha sucursal agregados por etapa

Escenario: aislamiento multitenant
  Dado un trato perteneciente al Tenant A
  Cuando un usuario del Tenant B intenta consultarlo
  Entonces recibe 404 NOT_FOUND
```

## Fuera de alcance

Creación dinámica de pipelines múltiples, automatizaciones por webhook de cambio de etapa, ponderación de probabilidad algorítmica.

## Pruebas mínimas

- Unitarias: validación de etapas del pipeline; herencia de sucursal del cliente; exigencia de `lostReason` en etapa `lost`; cálculo de totales en agregación kanban.
- E2E: ciclo de creación de trato → consulta en listado y kanban por sucursal → cambio de etapa → verificación de aislamiento entre tenants.
