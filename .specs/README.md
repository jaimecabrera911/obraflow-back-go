# HUs — ObraFlow Backend

Historias de usuario para el backend de ObraFlow sobre Go (`chi`, `pgx/v5`, PostgreSQL, `testing`).

## 1. Identidad, Acceso y Multitenancy

| ID | Historia | Módulo | Depende de | Estado |
|----|----------|--------|------------|:------:|
| [HU-001](auth/HU-001-registro-y-creacion-de-tenant.spec.md) | Registro y creación de tenant | auth | — | ✅ |
| [HU-002](auth/HU-002-verificacion-de-email.spec.md) | Verificación de email | auth | HU-001 | ✅ |
| [HU-003](auth/HU-003-inicio-de-sesion.spec.md) | Inicio de sesión | auth | HU-002 | ✅ |
| [HU-004](auth/HU-004-sesion-refresh-y-logout.spec.md) | Refresh y logout | auth | HU-003 | ✅ |
| [HU-005](auth/HU-005-cambio-de-tenant-activo.spec.md) | Cambio de tenant activo | auth | HU-003, HU-004 | ✅ |
| [HU-006](auth/HU-006-recuperacion-de-password.spec.md) | Recuperación de contraseña | auth | HU-002 | ✅ |
| [HU-007](auth/HU-007-perfil-y-cambio-de-password.spec.md) | Perfil y cambio de contraseña | auth | HU-003 | ✅ |
| [HU-008](tenants/HU-008-invitaciones.spec.md) | Invitar usuarios | tenants | HU-003, HU-013 | ✅ |
| [HU-009](tenants/HU-009-aceptar-invitacion.spec.md) | Aceptar invitación | tenants | HU-008 | ✅ |
| [HU-010](tenants/HU-010-miembros-del-tenant.spec.md) | Gestionar miembros | tenants | HU-008 | ✅ |
| [HU-011](tenants/HU-011-ajustes-del-tenant.spec.md) | Ajustes del tenant | tenants | HU-003 | ✅ |
| [HU-012](tenants/HU-012-superadmin-de-plataforma.spec.md) | Superadmin de plataforma | tenants | HU-008, HU-009 | ✅ |
| [HU-013](roles/HU-013-roles-y-catalogo-de-permisos.spec.md) | Roles y catálogo de permisos | roles | HU-003 | ✅ |
| [HU-014](roles/HU-014-roles-personalizados.spec.md) | Roles personalizados | roles | HU-013 | ✅ |
| [HU-015](roles/HU-015-autorizacion-por-permisos.spec.md) | Autorización por permisos | roles | HU-013 | ✅ |
| [HU-016](tenants/HU-016-sucursales-del-tenant.spec.md) | Sucursales del tenant | tenants | HU-003, HU-013 | ✅ |

## 2. Módulo CRM (Comercial y Ventas de Construcción)

| ID | Historia | Módulo | Depende de | Estado |
|----|----------|--------|------------|:------:|
| [HU-017](crm/HU-017-clientes-y-contactos.spec.md) | Clientes y contactos comerciales | crm | HU-003, HU-013, HU-016 | ✅ |
| [HU-018](crm/HU-018-pipeline-y-tratos.spec.md) | Pipeline y tratos / oportunidades | crm | HU-013, HU-016, HU-017 | ✅ |
| [HU-019](crm/HU-019-cotizaciones-comerciales.spec.md) | Cotizaciones comerciales con partidas | crm | HU-013, HU-018 | ✅ |
| [HU-020](crm/HU-020-actividades-comerciales.spec.md) | Actividades y bitácora comercial | crm | HU-013, HU-017, HU-018 | ✅ |
| [HU-021](crm/HU-021-conversion-trato-a-proyecto.spec.md) | Conversión de trato ganado a obra | crm | HU-016, HU-017, HU-018, HU-019 | ✅ |

Decisiones transversales, modelo de datos, catálogo de permisos y convenciones de API: [00-arquitectura.spec.md](00-arquitectura.spec.md).

## Orden de implementación

1. Base e identidad: HU-001 a HU-006, HU-013 a HU-015, HU-008 a HU-012, HU-007 y HU-016.
2. Módulo CRM: HU-017 (Clientes) → HU-018 (Tratos) → HU-019 (Cotizaciones) → HU-020 (Actividades) → HU-021 (Conversión a Obra).
3. Módulo Proyectos / Obras (Ejecución): WBS, diario de obra, avances.
