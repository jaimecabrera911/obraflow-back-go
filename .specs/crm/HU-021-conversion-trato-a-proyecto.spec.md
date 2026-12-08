# HU-021 — Conversión de trato ganado a obra / proyecto

- **Módulo**: crm
- **Prioridad**: alta
- **Actor**: miembro con permisos comerciales y de proyectos (`crm.deals.manage`, `projects.create`)
- **Depende de**: HU-016, HU-017, HU-018, HU-019

## Historia

Como director comercial o gerente de operaciones quiero convertir un trato adjudicado (`won`) en una obra o proyecto activo dentro del sistema, transfiriendo automáticamente la sucursal, el cliente, el monto presupuestado y las partidas cotizadas, para iniciar la ejecución operativa en la sede correspondiente sin duplicar información.

## Reglas de negocio

1. Un trato solo puede convertirse a obra si cumple:
   - Su etapa actual es `won` o se pasa a `won` durante la conversión.
   - Cuenta con al menos una cotización en estado `approved`. Si no tiene cotización aprobada → `400 VALIDATION_ERROR` (`NO_APPROVED_QUOTE`).
   - No ha sido convertido previamente a un proyecto (`projectId` debe ser nulo). Si ya fue convertido → `409 CONFLICT` (`DEAL_ALREADY_CONVERTED`).
2. Transacción de conversión:
   - Se crea un nuevo proyecto en `projects`:
     - `tenantId`: tenant activo.
     - `branchId`: sucursal del trato (`deal.branchId`).
     - `name`: nombre del proyecto (por defecto el título del trato o el provisto en el request body).
     - `code`: código único del proyecto en el tenant (ej: `OBRA-2026-001`).
     - `clientId`: cliente del trato.
     - `initialBudget`: total de la cotización aprobada.
     - `status`: `'planning'`.
   - Se transfieren las partidas de la cotización aprobada (`crm_quote_items`) como partidas base del presupuesto de obra (`project_budget_items`):
     - Misma categoría, descripción, unidad, cantidad y precio unitario.
   - Se actualiza el trato comercial:
     - `projectId`: id del nuevo proyecto creado.
     - `stage`: `'won'`.
3. Respuesta: `201 Created` con el ID del nuevo proyecto, su código, la sucursal asignada y la referencia bidireccional al trato comercial.
4. Idempotencia y trazabilidad: una vez convertida la oportunidad, la consulta del trato muestra el proyecto generado y los miembros pueden navegar entre el expediente comercial y la obra en ejecución.

## Endpoints

`POST /api/v1/crm/deals/:id/convert-to-project` (`crm.deals.manage`, `projects.create`)

```json
{
  "projectCode": "OBRA-2026-001",
  "projectName": "Edificio Residencial Altavista",
  "startDate": "2027-01-15T00:00:00.000Z",
  "estimatedEndDate": "2027-12-20T00:00:00.000Z"
}
```

`201 Created`:

```json
{
  "project": {
    "id": "uuid",
    "branchId": "uuid",
    "code": "OBRA-2026-001",
    "name": "Edificio Residencial Altavista",
    "status": "planning",
    "initialBudget": 245000000,
    "budgetItemsCount": 18,
    "createdAt": "2026-11-23T11:00:00.000Z"
  },
  "deal": {
    "id": "uuid",
    "stage": "won",
    "projectId": "uuid"
  }
}
```

## Criterios de aceptación

```gherkin
Escenario: conversión exitosa de trato ganado a obra heredando sucursal
  Dado un trato con cliente, sucursal asignada y una cotización aprobada con 5 partidas
  Cuando se ejecuta la conversión a obra con código "OBRA-2026-001"
  Entonces recibe 201 Created
  Y el proyecto se crea en estado planning con el cliente, sucursal y presupuesto de la cotización
  Y las 5 partidas cotizadas se transfieren como partidas base del proyecto
  Y el trato queda enlazado con el ID del proyecto creado

Escenario: trato sin cotización aprobada
  Dado un trato en negociación sin ninguna cotización aprobada
  Cuando se intenta convertir a obra
  Entonces recibe 400 VALIDATION_ERROR con error NO_APPROVED_QUOTE

Escenario: intento de doble conversión
  Dado un trato que ya fue convertido a un proyecto
  Cuando se intenta convertir nuevamente
  Entonces recibe 409 CONFLICT con error DEAL_ALREADY_CONVERTED
```

## Fuera de alcance

Traspaso automático a sistemas de nómina externos o compras anticipadas de materiales antes de iniciar la obra.

## Pruebas mínimas

- Unitarias: validación de cotización aprobada previa; transferencia correcta de `branchId`; integridad referencial de partidas transferidas; prevención de doble conversión.
- E2E: flujo de extremo a extremo: cliente con sucursal → trato → cotización con partidas → aprobación de cotización → conversión a obra → verificación de existencia y partidas en el módulo de proyectos con la misma sucursal.
