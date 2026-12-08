# HU-019 — Cotizaciones comerciales con partidas presupuestarias

- **Módulo**: crm
- **Prioridad**: alta
- **Actor**: miembro con `crm.quotes.manage`
- **Depende de**: HU-013, HU-018

## Historia

Como estimador o responsable comercial quiero generar cotizaciones comerciales desglosadas en partidas de obra (cantidades, unidades y precios unitarios) vinculadas a un trato, para presentar propuestas formales al cliente y controlar las versiones económicas.

## Reglas de negocio

1. Toda cotización (`crm_quotes`) pertenece a un tenant y a un trato específico (`dealId`).
2. Código de cotización (`code`): identificador legible único dentro del tenant (ej: `COT-2026-001`). `unique(tenant_id, code)`.
3. Estados de una cotización:
   - `draft` (Borrador: editable en cualquier momento).
   - `sent` (Enviada al cliente: congelada, solo se pueden registrar notas).
   - `approved` (Aprobada por el cliente: base para adjudicar la obra).
   - `rejected` (Rechazada por el cliente).
4. Partidas presupuestarias de la cotización (`crm_quote_items`):
   - `category`: capítulo o rubro (ej: "01 Obras preliminares", "02 Movimiento de tierras", "03 Estructura").
   - `description`: descripción del trabajo o ítem.
   - `unit`: unidad de medida válida (`m2`, `m3`, `kg`, `ml`, `pza`, `glb`, `ton`, `dia`, `mes`).
   - `quantity`: cantidad estimada (entero con base decimal x100, ej: 150.50 m2 = 15050).
   - `unitPrice`: precio unitario en centavos (ej: $45.00 = 4500).
   - `totalPrice`: calculado automáticamente (`round(quantity * unitPrice / 100)`).
5. Cálculo de totales de la cotización:
   - `subtotal`: sumatoria de `totalPrice` de todas las partidas.
   - `taxRate`: porcentaje de impuesto base 100 (ej: 19% = 1900, 16% = 1600, 0% = 0).
   - `taxAmount`: calculado automáticamente (`round(subtotal * taxRate / 10000)`).
   - `total`: `subtotal + taxAmount`.
6. Si una cotización pasa a estado `approved`, el `estimatedValue` del trato asociado se sincroniza automáticamente con el `total` de la cotización aprobada.
7. Una cotización en estado `sent`, `approved` o `rejected` no permite modificar sus partidas (`409 CONFLICT` con código `QUOTE_NOT_EDITABLE`). Para realizar cambios se debe crear una nueva versión de la cotización.
8. Permisos requeridos:
   - `crm.quotes.view` para consultar cotizaciones y partidas (`GET`).
   - `crm.quotes.manage` para crear, editar partidas y cambiar estado (`POST`, `PATCH`).

## Endpoints

`GET /api/v1/crm/deals/:dealId/quotes` (`crm.quotes.view`) → `200` lista de cotizaciones de un trato.

`POST /api/v1/crm/deals/:dealId/quotes` (`crm.quotes.manage`)

```json
{
  "code": "COT-2026-001",
  "currency": "USD",
  "taxRate": 1900,
  "validUntil": "2026-12-15T00:00:00.000Z",
  "notes": "Validez de la oferta 30 días calendario.",
  "items": [
    {
      "category": "01 Obras preliminares",
      "description": "Cerramiento perimetral de obra en lámina h=2.00m",
      "unit": "ml",
      "quantity": 12000,
      "unitPrice": 3500
    },
    {
      "category": "02 Movimiento de tierras",
      "description": "Excavación mecánica para cimentaciones",
      "unit": "m3",
      "quantity": 45000,
      "unitPrice": 1800
    }
  ]
}
```

`201 Created`: devuelve la cotización con sus partidas y totales calculados.

`GET /api/v1/crm/quotes/:id` (`crm.quotes.view`) → `200` detalle de cotización con sus partidas.

`PATCH /api/v1/crm/quotes/:id` (`crm.quotes.manage`) → `200` edición (solo si `draft`).

`POST /api/v1/crm/quotes/:id/status` (`crm.quotes.manage`)

```json
{ "status": "approved" }
```

`200 OK` con la cotización aprobada y sincronización del monto en el trato.

## Criterios de aceptación

```gherkin
Escenario: crear cotización con cálculo automático de totales
  Dado un trato existente en HU-018
  Cuando se crea una cotización con 2 partidas e IVA del 19%
  Entonces recibe 201 Created
  Y el subtotal corresponde exactamente a la suma de las partidas
  Y el total incluye el impuesto calculado
  Y el estado inicial es draft

Escenario: intentar editar cotización enviada o aprobada
  Dado una cotización en estado sent
  Cuando se intenta modificar sus partidas
  Entonces recibe 409 CONFLICT con error QUOTE_NOT_EDITABLE

Escenario: aprobar cotización
  Dado una cotización en estado sent con un total de $50,000.00
  Cuando se cambia su estado a approved
  Entonces recibe 200 OK
  Y el trato asociado actualiza su valor estimado al total de la cotización

Escenario: código de cotización duplicado en el tenant
  Dado que ya existe una cotización con código "COT-2026-001"
  Cuando se intenta crear otra cotización con el mismo código
  Entonces recibe 409 CONFLICT con error QUOTE_CODE_ALREADY_EXISTS
```

## Fuera de alcance

Generación y renderizado de PDF en servidor (se deja para el frontend o servicio documental), plantillas de cotizaciones repetitivas.

## Pruebas mínimas

- Unitarias: cálculo aritmético de subtotales, impuestos y totales de partidas; protección contra edición en estados finales; sincronización con `crm_deals`.
- E2E: flujo completo de creación de cotización con partidas → verificación de totales → transición a `approved` → validación de actualización en el trato.
