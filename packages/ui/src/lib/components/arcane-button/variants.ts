import type { VariantProps } from 'tailwind-variants';

import {
	StopIcon,
	PlayIcon,
	RefreshIcon,
	DownloadIcon,
	TrashIcon,
	BroomIcon,
	UpdateIcon,
	EditIcon,
	CheckIcon,
	AddIcon,
	CloseIcon,
	SaveIcon,
	RestartIcon,
	InspectIcon,
	FileTextIcon,
	TemplateIcon,
	type IconType,
	LoginIcon,
	OpenIdIcon,
	RedeployIcon,
	CodeIcon,
	HammerIcon,
	PauseIcon,
	ZapIcon,
	TagIcon,
	SearchIcon,
	ShieldCheckIcon,
	ImagesIcon,
	TestIcon,
	ContainersIcon
} from '#lib/icons.js';
import { labels } from '#lib/labels.js';
import { tv } from '#lib/utils.js';

const neutralOutlineTone =
	'border-border/80 bg-background/90 text-foreground shadow-button backdrop-blur-sm ' +
	'hover:border-border hover:bg-accent/60 hover:text-accent-foreground hover:shadow-button-hover ' +
	'dark:bg-card/70 dark:hover:bg-accent/40';

export const arcaneButtonVariants = tv({
	base:
		'inline-flex items-center justify-center gap-2 rounded-md text-sm font-medium whitespace-nowrap select-none ' +
		'border transition duration-200 ease-out ' +
		'active:scale-98 ' +
		'disabled:pointer-events-none disabled:opacity-55 disabled:saturate-[0.82] disabled:shadow-none ' +
		'aria-disabled:pointer-events-none aria-disabled:opacity-55 aria-disabled:saturate-[0.82] aria-disabled:shadow-none ' +
		'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background ' +
		"[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
	variants: {
		tone: {
			'outline-primary':
				'border-primary-tint/35 bg-primary-tint/12 text-foreground shadow-button backdrop-blur-sm ' +
				'hover:border-primary-tint/55 hover:bg-primary-tint/18 hover:shadow-button-hover ' +
				'dark:border-primary-tint/45 dark:bg-primary-tint/20 dark:text-foreground ' +
				'dark:hover:border-primary-tint/65 dark:hover:bg-primary-tint/28',
			'outline-primary-login':
				'w-full border-primary-tint/35 bg-primary-tint/12 text-foreground shadow-button backdrop-blur-sm ' +
				'hover:border-primary-tint/55 hover:bg-primary-tint/18 hover:shadow-button-hover ' +
				'dark:border-primary-tint/45 dark:bg-primary-tint/20 dark:text-foreground ' +
				'dark:hover:border-primary-tint/65 dark:hover:bg-primary-tint/28',
			'outline-destructive':
				'border-destructive/20 bg-destructive/[0.06] text-foreground! shadow-button ' +
				'hover:border-destructive/40 hover:bg-destructive/[0.1] hover:shadow-button-hover ' +
				'dark:border-destructive/30 dark:bg-destructive/[0.12] dark:text-destructive-foreground ' +
				'dark:hover:border-destructive/50 dark:hover:bg-destructive/[0.18]',
			'outline-success':
				'border-success/20 bg-success/[0.06] text-foreground! shadow-button ' +
				'hover:border-success/40 hover:bg-success/[0.1] hover:shadow-button-hover ' +
				'dark:border-success/30 dark:bg-success/[0.12] dark:text-success ' +
				'dark:hover:border-success/50 dark:hover:bg-success/[0.18]',
			'outline-info':
				'border-info/20 bg-info/[0.06] text-foreground! shadow-button ' +
				'hover:border-info/40 hover:bg-info/[0.1] hover:shadow-button-hover ' +
				'dark:border-info/30 dark:bg-info/[0.12] dark:text-info ' +
				'dark:hover:border-info/50 dark:hover:bg-info/[0.18]',
			'outline-warning':
				'border-warning/20 bg-warning/[0.06] text-foreground! shadow-button ' +
				'hover:border-warning/40 hover:bg-warning/[0.1] hover:shadow-button-hover ' +
				'dark:border-warning/30 dark:bg-warning/[0.12] dark:text-warning ' +
				'dark:hover:border-warning/50 dark:hover:bg-warning/[0.18]',
			'outline-tag': neutralOutlineTone,
			'outline-scan': neutralOutlineTone,
			'outline-commit': neutralOutlineTone,
			'outline-build': neutralOutlineTone,
			'outline-sync': neutralOutlineTone,
			'outline-archive': neutralOutlineTone,

			outline: neutralOutlineTone,

			ghost:
				'border-transparent bg-transparent text-foreground! shadow-none ' +
				'hover:bg-accent/50 hover:text-accent-foreground dark:hover:bg-accent/30',
			link: 'border-transparent bg-transparent text-primary-text shadow-none underline-offset-4 hover:bg-primary/5 hover:underline'
		},
		size: {
			default: 'h-9 px-4 py-2 has-[svg]:px-3',
			sm: 'h-8 gap-1.5 rounded-md px-3 has-[svg]:px-2.5',
			lg: 'h-10 rounded-lg px-5 has-[svg]:px-4',
			icon: 'size-9 p-0',
			card: 'min-h-14 w-full justify-start gap-3 rounded-xl p-3 text-left'
		},
		hoverEffect: {
			none: '',
			lift: 'hover-lift'
		}
	},
	defaultVariants: {
		tone: 'outline-primary',
		size: 'default',
		hoverEffect: 'none'
	}
});

export type ArcaneButtonTone = VariantProps<typeof arcaneButtonVariants>['tone'];
export type ArcaneButtonSize = VariantProps<typeof arcaneButtonVariants>['size'];
export type ArcaneButtonHoverEffect = VariantProps<typeof arcaneButtonVariants>['hoverEffect'];

export type ActionConfig = {
	defaultLabel?: () => string;
	IconComponent?: IconType;
	tone: ArcaneButtonTone;
	loadingLabel?: () => string;
};

export const actionConfigs = {
	base: {
		tone: 'outline'
	},
	start: {
		defaultLabel: () => labels.common_start(),
		IconComponent: PlayIcon,
		tone: 'outline-primary',
		loadingLabel: () => labels.common_action_starting()
	},
	start_all: {
		defaultLabel: () => labels.quick_actions_start_all(),
		IconComponent: PlayIcon,
		tone: 'outline-success',
		loadingLabel: () => labels.common_action_starting()
	},
	deploy: {
		defaultLabel: () => labels.common_up(),
		IconComponent: PlayIcon,
		tone: 'outline-primary',
		loadingLabel: () => labels.common_action_deploying()
	},
	build: {
		defaultLabel: () => labels.build(),
		IconComponent: HammerIcon,
		tone: 'outline-build',
		loadingLabel: () => labels.starting_build()
	},
	stop: {
		defaultLabel: () => labels.common_stop(),
		IconComponent: StopIcon,
		tone: 'outline-destructive',
		loadingLabel: () => labels.common_action_stopping()
	},
	stop_all: {
		defaultLabel: () => labels.quick_actions_stop_all(),
		IconComponent: StopIcon,
		tone: 'outline-info',
		loadingLabel: () => labels.common_action_stopping()
	},
	pause: {
		defaultLabel: () => labels.common_pause(),
		IconComponent: PauseIcon,
		tone: 'outline-warning',
		loadingLabel: () => labels.common_processing()
	},
	unpause: {
		defaultLabel: () => labels.common_unpause(),
		IconComponent: PlayIcon,
		tone: 'outline-success',
		loadingLabel: () => labels.common_processing()
	},
	kill: {
		defaultLabel: () => labels.common_kill(),
		IconComponent: ZapIcon,
		tone: 'outline-destructive',
		loadingLabel: () => labels.common_action_killing()
	},
	remove: {
		defaultLabel: () => labels.common_remove(),
		IconComponent: TrashIcon,
		tone: 'outline-destructive',
		loadingLabel: () => labels.common_action_removing()
	},
	prune: {
		defaultLabel: () => labels.quick_actions_prune_system(),
		IconComponent: BroomIcon,
		tone: 'outline-destructive',
		loadingLabel: () => labels.common_action_removing()
	},
	restart: {
		defaultLabel: () => labels.common_restart(),
		IconComponent: RestartIcon,
		tone: 'outline',
		loadingLabel: () => labels.common_action_restarting()
	},
	pull: {
		defaultLabel: () => labels.pull(),
		IconComponent: DownloadIcon,
		tone: 'outline',
		loadingLabel: () => labels.common_action_pulling()
	},
	tag: {
		defaultLabel: () => labels.images_tag_image(),
		IconComponent: TagIcon,
		tone: 'outline-tag',
		loadingLabel: () => labels.common_processing()
	},
	scan: {
		defaultLabel: () => labels.vuln_scan(),
		IconComponent: SearchIcon,
		tone: 'outline-scan',
		loadingLabel: () => labels.common_processing()
	},
	patch: {
		defaultLabel: () => labels.images_patch(),
		IconComponent: ShieldCheckIcon,
		tone: 'outline-scan',
		loadingLabel: () => labels.common_processing()
	},
	test: {
		defaultLabel: () => labels.test_connection(),
		IconComponent: TestIcon,
		tone: 'outline-info',
		loadingLabel: () => labels.environments_testing_connection()
	},
	archive: {
		defaultLabel: () => labels.projects_archive(),
		IconComponent: ContainersIcon,
		tone: 'outline-archive',
		loadingLabel: () => labels.common_processing()
	},
	commit: {
		defaultLabel: () => labels.commit(),
		IconComponent: ImagesIcon,
		tone: 'outline-commit',
		loadingLabel: () => labels.common_processing()
	},
	redeploy: {
		defaultLabel: () => labels.common_redeploy(),
		IconComponent: RedeployIcon,
		tone: 'outline-primary',
		loadingLabel: () => labels.common_action_redeploying()
	},
	refresh: {
		defaultLabel: () => labels.common_refresh(),
		IconComponent: RefreshIcon,
		tone: 'outline',
		loadingLabel: () => labels.common_refresh()
	},
	sync: {
		defaultLabel: () => labels.resource_sync_cap(),
		IconComponent: RefreshIcon,
		tone: 'outline-sync',
		loadingLabel: () => labels.common_syncing()
	},
	inspect: {
		defaultLabel: () => labels.common_inspect(),
		IconComponent: InspectIcon,
		tone: 'outline',
		loadingLabel: () => labels.common_action_inspecting()
	},
	edit: {
		defaultLabel: () => labels.common_edit(),
		IconComponent: EditIcon,
		tone: 'outline',
		loadingLabel: () => labels.common_saving()
	},
	confirm: {
		defaultLabel: () => labels.common_confirm(),
		IconComponent: CheckIcon,
		tone: 'outline-primary',
		loadingLabel: () => labels.common_action_confirming()
	},
	save: {
		defaultLabel: () => labels.common_save(),
		IconComponent: SaveIcon,
		tone: 'outline-primary',
		loadingLabel: () => labels.common_saving()
	},
	create: {
		defaultLabel: () => labels.common_create(),
		IconComponent: AddIcon,
		tone: 'outline-primary',
		loadingLabel: () => labels.common_action_creating()
	},
	template: {
		defaultLabel: () => labels.common_use_template(),
		IconComponent: TemplateIcon,
		tone: 'outline-primary',
		loadingLabel: () => labels.common_action_creating()
	},
	logs: {
		defaultLabel: () => labels.common_logs(),
		IconComponent: FileTextIcon,
		tone: 'ghost',
		loadingLabel: () => labels.common_action_fetching_logs()
	},
	json: {
		defaultLabel: () => labels.common_parsed(),
		IconComponent: CodeIcon,
		tone: 'outline',
		loadingLabel: () => labels.common_processing()
	},
	cancel: {
		defaultLabel: () => labels.common_cancel(),
		IconComponent: CloseIcon,
		tone: 'outline',
		loadingLabel: () => labels.common_action_cancelling()
	},
	update: {
		defaultLabel: () => labels.common_update(),
		IconComponent: UpdateIcon,
		tone: 'outline-primary',
		loadingLabel: () => labels.common_action_updating()
	},
	login: {
		defaultLabel: () => labels.auth_signin_button(),
		IconComponent: LoginIcon,
		tone: 'outline-primary-login',
		loadingLabel: () => labels.auth_signing_in()
	},
	oidc_login: {
		defaultLabel: () => labels.auth_oidc_signin(),
		IconComponent: OpenIdIcon,
		tone: 'outline',
		loadingLabel: () => labels.auth_signing_in()
	}
} satisfies Record<string, ActionConfig>;

export type Action = keyof typeof actionConfigs;
