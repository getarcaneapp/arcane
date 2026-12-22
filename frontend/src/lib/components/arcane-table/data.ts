import {
	GlobeIcon,
	FolderOpenIcon,
	VerifiedCheckIcon,
	AlertIcon,
	InfoIcon,
	CloseIcon,
	CheckIcon,
	UpdateIcon,
	PlayIcon,
	StopIcon,
	ShieldCheckIcon,
	ShieldAlertIcon,
	ShieldXIcon
} from '#lib/icons/index.js';
import { m } from '#lib/paraglide/messages.js';

import type { FilterOption } from './arcane-table.types.svelte';

export const usageFilters: FilterOption[] = [
	{
		value: true,
		label: m.common_in_use(),
		icon: VerifiedCheckIcon
	},
	{
		value: false,
		label: m.common_unused(),
		icon: AlertIcon
	}
];

export const imageUpdateFilters: FilterOption[] = [
	{
		value: 'has_update',
		label: m.images_has_updates(),
		icon: UpdateIcon
	},
	{
		value: 'up_to_date',
		label: m.images_no_updates(),
		icon: VerifiedCheckIcon
	},
	{
		value: 'error',
		label: m.common_error(),
		icon: CloseIcon
	},
	{
		value: 'unknown',
		label: m.common_unknown(),
		icon: InfoIcon
	}
];

export const hardenedImageFilters: FilterOption[] = [
	{
		value: true,
		label: m.hardened(),
		icon: ShieldCheckIcon
	},
	{
		value: 'ending_soon',
		label: m.ending_soon(),
		icon: ShieldAlertIcon
	},
	{
		value: 'end_of_life',
		label: m.end_of_life(),
		icon: ShieldXIcon
	},
	{
		value: false,
		label: m.not_hardened(),
		icon: InfoIcon
	}
];

export const severityFilters: FilterOption[] = [
	{
		value: 'info',
		label: m.info(),
		icon: InfoIcon
	},
	{
		value: 'success',
		label: m.common_success(),
		icon: CheckIcon
	},
	{
		value: 'warning',
		label: m.warning(),
		icon: AlertIcon
	},
	{
		value: 'error',
		label: m.common_error(),
		icon: CloseIcon
	}
];

export const vulnerabilitySeverityFilters: FilterOption[] = [
	{
		value: 'CRITICAL',
		label: m.vuln_severity_critical(),
		dotClass: 'bg-destructive'
	},
	{
		value: 'HIGH',
		label: m.vuln_severity_high(),
		dotClass: 'bg-orange'
	},
	{
		value: 'MEDIUM',
		label: m.vuln_severity_medium(),
		dotClass: 'bg-warning'
	},
	{
		value: 'LOW',
		label: m.vuln_severity_low(),
		dotClass: 'bg-success'
	},
	{
		value: 'UNKNOWN',
		label: m.common_unknown(),
		dotClass: 'bg-muted-foreground'
	}
];

export const templateTypeFilters: FilterOption[] = [
	{
		value: 'false',
		label: m.local(),
		icon: FolderOpenIcon
	},
	{
		value: 'true',
		label: m.templates_remote(),
		icon: GlobeIcon
	}
];

// Values match the backend container `status` filter.
export const containerStatusFilters: FilterOption[] = [
	{
		value: 'running',
		label: m.common_running(),
		icon: PlayIcon
	},
	{
		value: 'stopped',
		label: m.common_stopped(),
		icon: StopIcon
	},
	{
		value: 'unhealthy',
		label: m.health_status_unhealthy(),
		icon: AlertIcon
	}
];

export const projectStatusFilters: FilterOption[] = [
	{
		value: 'running',
		label: m.common_running(),
		icon: PlayIcon
	},
	{
		value: 'stopped',
		label: m.common_stopped(),
		icon: StopIcon
	},
	{
		value: 'partially running',
		label: m.projects_status_partial(),
		icon: AlertIcon
	},
	{
		value: 'unknown',
		label: m.common_unknown(),
		icon: InfoIcon
	}
];
