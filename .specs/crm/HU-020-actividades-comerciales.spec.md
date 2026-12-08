# HU-020 — Actividades y bitácora comercial

- **Módulo**: crm
- **Prioridad**: media
- **Actor**: miembro con `crm.activities.manage`
- **Depende de**: HU-013, HU-017, HU-018

## Historia

Como asesor comercial o residente de proyectos quiero programar y registrar llamadas, visitas a terreno, reuniones y notas asociadas a clientes y tratos, para conservar la trazabilidad de las interacciones previas a la adjudicación de la obra.

## Reglas de negocio

1. Toda actividad (`crm_activities`) pertenece a un tenant y puede asociarse a un cliente (`clientId`), a un trato (`dealId`) o a ambos. Al menos uno de los dos debe estar presente.
2. Tipos de actividad permitidos (`type`):
   - `call` (Llamada telefónica)
   - `meeting` (Reunión comercial o de coordinación)
   - `site_visit` (Visita a terreno / obra)
   - `email` (Intercambio de correo electrónico)
   - `note` (Nota interna de seguimiento)
3. Campos de una actividad:
   - `title`: descripción breve (2–120 caracteres, ej: "Visita de levantamiento topográfico").
   - `description`: notas o minuta detallada de la interacción (opcional).
   - `scheduledAt`: fecha y hora programada (opcional para notas, obligatoria para llamadas/reuniones/visitas futuras).
   - `completedAt`: fecha y hora de completitud (null si está pendiente).
   - `userId`: usuario que registró o ejecutó la actividad.
4. `GET /api/v1/crm/activities` lista las actividades con filtros por `dealId`, `clientId`, `userId`, `type` y estado (`pending` | `completed`).
5. `POST /api/v1/crm/activities` crea una nueva actividad.
6. `POST /api/v1/crm/activities/:id/complete` marca la actividad como completada (`completedAt = now()`) y permite añadir notas finales de conclusión.
7. `DELETE /api/v1/crm/activities/:id` elimina la actividad (`204`).
8. Permisos requeridos:
   - `crm.activities.view` para consultar historial (`GET`).
   - `crm.activities.manage` para registrar, completar y borrar (`POST`, `DELETE`).

## Endpoints

`GET /api/v1/crm/activities?dealId=&clientId=&status=&page=1&limit=20` (`crm.activities.view`) → `200`

`POST /api/v1/crm/activities` (`crm.activities.manage`)

```json
{
  "dealId": "uuid",
  "clientId": "uuid",
  "type": "site_visit",
  "title": "Inspección técnica de suelo y accesos",
  "description": "Reunión en terreno con el ingeniero de suelos del cliente para revisar cotas.",
  "scheduledAt": "2026-12-05T14:00:00.000Z"
}
```

`201 Created` con la actividad creada.

`POST /api/v1/crm/activities/:id/complete` (`crm.activities.manage`)

```json
{
  "resultNotes": "Terreno verificado; se requiere muro de contención en linderos sur."
}
```

`200 OK` con la actividad marcada como completada.

`DELETE /api/v1/crm/activities/:id` (`crm.activities.manage`) → `204`

## Criterios de aceptación

```gherkin
Escenario: programar visita a terreno
  Dado un trato (HU-018) y cliente (HU-017) válidos
  Cuando se registra una actividad tipo site_visit programada a futuro
  Entonces recibe 201 Created
  Y la actividad aparece como pendiente (completedAt es null)

Escenario: completar actividad
  Dado una actividad pendiente
  Cuando se envía la solicitud de completado con notas de resultado
  Entonces recibe 200 OK
  Y completedAt queda establecido en la fecha actual
  Y las notas de resultado se guardan en la bitácora

Escenario: actividad sin cliente ni trato
  Cuando se intenta crear una actividad sin clientId ni dealId
  Entonces recibe 400 VALIDATION_ERROR
```

## Fuera de alcance

Sincronización bidireccional con Google Calendar o Outlook, notificaciones push al móvil.

## Pruebas mínimas

- Unitarias: validación de presencia de `clientId` o `dealId`; tipos válidos de actividad; cambio de estado a completado.
- E2E: registro de actividad vinculada a un trato → completado con notas → listado cronológico de bitácora.
