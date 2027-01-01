package settings

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	SettingVariable struct {
		Key   string
		Value string
	}

	SettingVisibility int

	SettingScope string

	settingFieldMeta struct {
		key                 string
		envName             string
		defaultValue        string
		valueType           string
		scope               SettingScope
		values              []string
		min                 kit.Option[float64]
		max                 kit.Option[float64]
		index               int
		position            int
		isPublic            bool
		isVisibleToNonAdmin bool
		isSensitive         bool
		isEncrypted         bool
		isInternal          bool
	}

	//nolint:lll // Reflection metadata must remain in single struct-tag literals.
	Settings struct {
		ProjectsDirectory                     SettingVariable `key:"projectsDirectory" default:"/app/data/projects" meta:"label=Projects Directory;type=text;keywords=projects,directory,path,folder,location,storage,files,compose,docker-compose;category=storage;description=Configure where project files are stored" catmeta:"id=storage;title=Storage & Limits;icon=volumes;url=/settings/storage;description=Configure storage paths, upload limits, and Git sync file limits"`
		ProjectsDirectories                   SettingVariable `key:"projectsDirectories" default:"[]" meta:"label=Additional Projects Directories;type=json;keywords=projects,directories,directory,paths,roots,folders,locations,storage,compose,docker-compose;category=storage;description=Additional directories scanned recursively for Compose projects"`
		TemplatesDirectory                    SettingVariable `key:"templatesDirectory" default:"/app/data/templates" meta:"label=Templates Directory;type=text;keywords=templates,directory,path,folder,location,storage,compose,docker-compose;category=storage;description=Configure where local compose template folders are discovered"`
		FollowProjectSymlinks                 SettingVariable `key:"followProjectSymlinks" default:"false" meta:"label=Follow Project Symlinks;type=boolean;keywords=projects,symlink,symlinks,symbolic links,compose,directory,discovery;category=storage;description=Treat symlinked child directories inside the projects directory as Docker Compose projects"`
		SwarmStackSourcesDirectory            SettingVariable `key:"swarmStackSourcesDirectory" default:"/app/data/swarm/sources" meta:"label=Swarm Stack Sources Directory;type=text;keywords=swarm,stacks,stack,source,sources,directory,path,folder,location,storage,compose,env;category=storage;description=Configure where swarm stack source files are stored"`
		DiskUsagePath                         SettingVariable `key:"diskUsagePath" default:"/app/data/projects" meta:"label=Disk Usage Path;type=text;keywords=disk,usage,path,storage,folder,files;category=storage;description=Path used for disk usage calculations"`
		DashboardDiskWarningPercent           SettingVariable `key:"dashboardDiskWarningPercent,authrequired" default:"85" meta:"label=Dashboard Disk Warning Threshold;type=integer;min=0;max=100;keywords=disk,usage,warning,threshold,dashboard,attention,full,storage;category=storage;description=Disk usage percentage that lists the agent as a warning in the dashboard Needs attention list. Set 0 to disable."`
		DashboardDiskCriticalPercent          SettingVariable `key:"dashboardDiskCriticalPercent,authrequired" default:"95" meta:"label=Dashboard Disk Critical Threshold;type=integer;min=0;max=100;keywords=disk,usage,critical,threshold,dashboard,attention,full,storage;category=storage;description=Disk usage percentage that lists the agent as critical in the dashboard Needs attention list. Set 0 to disable."`
		BaseServerURL                         SettingVariable `key:"baseServerUrl,authrequired" default:"http://localhost" meta:"label=Base Server URL;type=text;keywords=base,url,server,domain,host,endpoint,address,link;category=docker;description=Set the base URL for the application" catmeta:"id=docker;title=Docker;icon=database;url=/settings/docker;description=Configure Docker defaults, image registries, and scheduled prune options"`
		EnableGravatar                        SettingVariable `key:"enableGravatar,authrequired" default:"false" meta:"label=Enable Gravatar;type=boolean;keywords=gravatar,avatar,profile,picture,image,user,photo;category=users;description=Enable Gravatar profile pictures for users"`
		AvatarMaxUploadSizeMb                 SettingVariable `key:"avatarMaxUploadSizeMb,authrequired,manager" default:"2" meta:"label=Avatar Max Upload Size (MB);type=integer;min=1;max=50;keywords=avatar,profile,picture,upload,size,limit,maximum,image,user,photo,mb;category=users;description=Maximum size in MB for profile picture uploads"`
		DefaultShell                          SettingVariable `key:"defaultShell,authrequired" default:"/bin/sh" meta:"label=Default Shell;type=text;keywords=shell,default,shellpath,path,login;category=docker;description=Default shell to use for commands"`
		ExperimentalFeaturesEnabled           SettingVariable `key:"experimentalFeaturesEnabled,authrequired,manager" default:"false" meta:"label=Experimental Features;type=boolean;keywords=experimental,features,beta,preview,flags;category=general;description=Enable experimental features that may change or be removed in future releases"`
		DevelopmentBrandingEnabled            SettingVariable `key:"developmentBrandingEnabled,public,manager" default:"true" meta:"label=Development Branding;type=boolean;keywords=development,branding,logo,icon,favicon,next,dev,preview,prerelease;category=branding;description=Show the development icon instead of the standard Arcane logo on non-stable builds" catmeta:"id=branding;title=Branding;icon=palette;url=/system/branding;description=Replace the Arcane logos and icons with your own images"`
		InstanceName                          SettingVariable `key:"instanceName,public,manager" default:"" meta:"label=Instance Name;type=text;keywords=instance,name,title,browser,tab,window,login,branding;category=branding;description=Name shown in the browser title, including on the login page"`
		AllEnvironmentsLimit                  SettingVariable `key:"allEnvironmentsLimit,public,manager" default:"64" meta:"label=Agent Limit;type=integer;min=2;max=256;keywords=all,environments,limit,maximum,preview,merged,scope,request;category=connectivity;description=Maximum agents a list includes" catmeta:"id=connectivity;title=Connectivity;icon=connection;url=/system/connectivity;description=Agent limits, parallel upgrades, and cached data lifetime"`
		FrontendCacheMinutes                  SettingVariable `key:"frontendCacheMinutes,public,manager" default:"10" meta:"label=Cached Data Lifetime;type=integer;min=1;max=120;keywords=cache,cached,data,lifetime,navigation,instant,browser,frontend,minutes;category=connectivity;description=Minutes the browser keeps page data after leaving the page"`
		EnvironmentHealthInterval             SettingVariable `key:"environmentHealthInterval" default:"*/2 * * * *" meta:"label=Agent Health Check Interval;type=cron;keywords=environment,health,check,interval,frequency,heartbeat,status,monitoring,uptime,jobs,schedule;description=How often to check agent connectivity (cron expression)" catmeta:"id=jobschedule;title=Automations;icon=jobs;url=/settings/automations;description=Configure how often Arcane background jobs run"`
		AutoUpdate                            SettingVariable `key:"autoUpdate" default:"false" meta:"label=Auto Update;type=boolean;keywords=auto,update,automatic,upgrade,refresh,restart,deploy;category=jobschedule;description=Automatically update containers when new images are available"`
		PruneAfterUpdating                    SettingVariable `key:"pruneAfterUpdating" default:"false" meta:"label=Prune after updating;type=boolean;keywords=prune,update,image,remove,cleanup;category=jobschedule;description=Remove the old image after a successful update if nothing else uses it."`
		AutoUpdateInterval                    SettingVariable `key:"autoUpdateInterval" default:"0 0 * * *" meta:"label=Auto Update Interval;type=cron;keywords=auto,update,interval,frequency,schedule,automatic,timing;category=jobschedule;description=How often to check for automatic updates (cron expression)"`
		AutoUpdateDelay                       SettingVariable `key:"autoUpdateDelay" default:"0" meta:"label=Auto Update Delay;type=integer;min=0;max=8760;keywords=auto,update,delay,hours,wait,age,supply,chain,security,quarantine;category=jobschedule;description=Hours a new image must be available before auto-update applies it (0 = immediately)"`
		AutoUpdateMode                        SettingVariable `key:"autoUpdateMode" default:"exclude" meta:"label=Auto Update Mode;type=select;values=exclude|include;keywords=auto,update,mode,include,exclude,opt,in,only,list;category=jobschedule;description=exclude updates every container except the listed ones. include only updates the listed containers and those labelled com.getarcaneapp.arcane.updater=true"`
		AutoUpdateExcludedContainers          SettingVariable `key:"autoUpdateExcludedContainers" default:"" meta:"label=Auto Update Containers;type=text;keywords=exclude,include,containers,ignore,skip,list;category=jobschedule;description=Comma-separated list of containers. Auto-update skips them in exclude mode and only updates them in include mode"`
		PollingEnabled                        SettingVariable `key:"pollingEnabled" default:"true" meta:"label=Enable Polling;type=boolean;keywords=polling,check,monitor,watch,scan,detection,automatic;category=jobschedule;description=Enable automatic checking for image updates"`
		PollingInterval                       SettingVariable `key:"pollingInterval" default:"0 * * * *" meta:"label=Polling Interval;type=cron;keywords=interval,frequency,schedule,time,minutes,period,delay;category=jobschedule;description=How often to check for image updates (cron expression)"`
		GithubToken                           SettingVariable `key:"githubToken,sensitive" default:"" meta:"label=GitHub Token;type=password;keywords=github,token,release,notes,rate,limit,api;category=jobschedule;description=Optional GitHub token used to fetch image release notes with a higher API rate limit"`
		ImageEventWatcherEnabled              SettingVariable `key:"imageEventWatcherEnabled" default:"false" meta:"label=Enable Event-Driven Image Checks;type=boolean;keywords=image,updates,event,watcher,registry,rate,limit;category=jobschedule;description=Check image registries immediately after Docker image events; registry rate limits may apply"`
		CheckUnusedImages                     SettingVariable `key:"checkUnusedImages" default:"false" meta:"label=Check Unused Images;type=boolean;keywords=unused,image,updates,check,polling,registry;category=jobschedule;description=Also check images for updates if nothing uses them"`
		DockerClientRefreshInterval           SettingVariable `key:"dockerClientRefreshInterval" default:"*/5 * * * *" meta:"label=Docker Client Refresh Interval;type=cron;keywords=docker,client,refresh,daemon,api,version,reconnect,renegotiate,schedule;category=jobschedule;description=How often to refresh the cached Docker client API version (cron expression)"`
		EventCleanupInterval                  SettingVariable `key:"eventCleanupInterval" default:"0 */6 * * *" meta:"label=Event Cleanup Interval;type=cron;keywords=events,cleanup,retention,interval,frequency,schedule,history,logs,jobs;description=How often to delete old events (cron expression)"`
		ExpiredSessionsCleanupInterval        SettingVariable `key:"expiredSessionsCleanupInterval" default:"0 0 * * *" meta:"label=Expired Sessions Cleanup Interval;type=cron;keywords=sessions,cleanup,retention,expired,revoked,interval,frequency,schedule,auth,jobs;description=How often to delete expired and old revoked sessions (cron expression)"`
		ActivityHistoryRetentionDays          SettingVariable `key:"activityHistoryRetentionDays" default:"30" meta:"label=Activity History Retention;type=integer;min=0;keywords=activity,history,retention,days,cleanup,background,tasks;category=activity;description=Delete completed Activity Center entries older than this many days. Set 0 to disable age-based cleanup." catmeta:"id=activity;title=Activity;icon=activity;url=/settings/activity;description=Configure Activity Center history and cleanup"`
		UpgradeLogRetentionDays               SettingVariable `key:"upgradeLogRetentionDays" default:"3" meta:"label=Upgrade Log Retention;type=integer;min=0;max=3650;keywords=upgrade,logs,retention,days,cleanup;category=activity;description=Delete upgrade log files older than this many days. Cleanup runs hourly. Set 0 to keep logs indefinitely."`
		UpgradeMaxParallelAgents              SettingVariable `key:"upgradeMaxParallelAgents,manager" default:"4" meta:"label=Parallel Agent Upgrades;type=integer;min=1;max=16;keywords=upgrade,update,all,agents,environments,parallel,concurrency,limit;category=connectivity;description=Maximum remote agents upgraded at once by Update all. The manager always upgrades last."`
		ActivityHistoryMaxEntries             SettingVariable `key:"activityHistoryMaxEntries" default:"1000" meta:"label=Activity History Limit;type=integer;min=0;keywords=activity,history,limit,entries,count,cleanup,background,tasks;category=activity;description=Maximum completed Activity Center entries to keep per agent. Set 0 to disable count-based cleanup."`
		MetricsEnabled                        SettingVariable `key:"metricsEnabled,public" default:"true" meta:"label=Metrics History;type=boolean;keywords=metrics,history,monitoring,cpu,memory,disk,network,load,charts;category=metrics;description=Record host, container, and project resource usage for the historical metrics charts" catmeta:"id=metrics;title=Metrics;icon=metrics;url=/settings/metrics;description=Configure resource history, sampling, and alerts"`
		MetricsSampleInterval                 SettingVariable `key:"metricsSampleInterval" default:"30" meta:"label=Metrics Sample Interval;type=integer;min=10;max=3600;keywords=metrics,history,sample,interval,seconds,monitoring;category=metrics;description=Seconds between metrics samples"`
		MetricsRetentionDays                  SettingVariable `key:"metricsRetentionDays" default:"7" meta:"label=Metrics Retention;type=integer;min=1;max=90;keywords=metrics,history,retention,days,cleanup,monitoring;category=metrics;description=Delete metrics samples older than this many days"`
		MetricsAlertsEnabled                  SettingVariable `key:"metricsAlertsEnabled" default:"false" meta:"label=Metrics Alerts;type=boolean;keywords=metrics,alerts,threshold,notifications,cpu,memory,disk,monitoring;category=metrics;description=Notify when host CPU, memory, or disk usage stays above its threshold, and again when it recovers"`
		MetricsAlertCPUPercent                SettingVariable `key:"metricsAlertCpuPercent" default:"90" meta:"label=CPU Alert Threshold;type=integer;min=0;max=100;keywords=metrics,alerts,threshold,cpu;category=metrics;description=CPU usage percentage that triggers an alert. Set 0 to disable."`
		MetricsAlertMemoryPercent             SettingVariable `key:"metricsAlertMemoryPercent" default:"90" meta:"label=Memory Alert Threshold;type=integer;min=0;max=100;keywords=metrics,alerts,threshold,memory,ram;category=metrics;description=Memory usage percentage that triggers an alert. Set 0 to disable."`
		MetricsAlertDiskPercent               SettingVariable `key:"metricsAlertDiskPercent" default:"90" meta:"label=Disk Alert Threshold;type=integer;min=0;max=100;keywords=metrics,alerts,threshold,disk,storage;category=metrics;description=Disk usage percentage that triggers an alert. Set 0 to disable."`
		MetricsAlertCPUTemperature            SettingVariable `key:"metricsAlertCpuTemperature" default:"75" meta:"label=CPU Temperature Alert Threshold;type=integer;min=0;max=150;keywords=metrics,alerts,threshold,cpu,temperature;category=metrics;description=CPU temperature in Celsius that triggers an alert. Set 0 to disable."`
		MetricsAlertDurationMinutes           SettingVariable `key:"metricsAlertDurationMinutes" default:"5" meta:"label=Alert Duration;type=integer;min=1;max=1440;keywords=metrics,alerts,duration,minutes,sustained;category=metrics;description=Minutes a metric must stay above its threshold before alerting"`
		MaxConcurrentActivities               SettingVariable `key:"maxConcurrentActivities" default:"5" meta:"label=Concurrent Activity Limit;type=integer;min=0;keywords=activity,concurrency,limit,queue,parallel,bulk,background,tasks;category=activity;description=Maximum long-running activities per agent before new ones queue. Set 0 for unlimited."`
		AutoInjectEnv                         SettingVariable `key:"autoInjectEnv" default:"false" meta:"label=Auto Inject Env Variables;type=boolean;keywords=auto,inject,env,environment,variables,interpolation;category=docker;description=Automatically inject project .env variables into all containers"`
		ComposeHistoryLimit                   SettingVariable `key:"composeHistoryLimit" default:"10" meta:"label=Compose History Limit;type=integer;min=0;max=100;keywords=compose,projects,history,revisions,limit;category=docker;description=Maximum number of Compose file revisions to keep per project. Set to 0 to disable history."`
		DefaultDeployPullPolicy               SettingVariable `key:"defaultDeployPullPolicy" default:"missing" meta:"label=Default Deploy Pull Policy;type=select;values=missing|always|never;keywords=deploy,pull,policy,compose,up,missing,always;category=docker;description=Default image pull policy when deploying projects"`
		ToolsImageVersion                     SettingVariable `key:"toolsImageVersion" default:"latest" meta:"label=Tools Image Version;type=text;keywords=tools,image,version,tag,helper;category=docker;description=Version of the Arcane tools helper image"`
		ToolsImageAlwaysPull                  SettingVariable `key:"toolsImageAlwaysPull" default:"false" meta:"label=Always Pull Tools Image;type=boolean;keywords=tools,image,pull,cache,helper;category=docker;description=Pull the selected tools image even when it exists locally"`
		ToolsImageRegistry                    SettingVariable `key:"toolsImageRegistry" default:"ghcr.io" meta:"label=Tools Image Registry;type=select;values=ghcr.io|docker.io;keywords=tools,image,registry,ghcr,docker,hub,helper,volume;category=docker;description=Container registry used to pull the Arcane tools helper image"`
		RusticImageVersion                    SettingVariable `key:"rusticImageVersion" default:"latest" meta:"label=Rustic Image Version;type=text;keywords=rustic,backup,restore,image,version,tag,helper;category=docker;description=Version of the Rustic image that runs backups"`
		RusticImageAlwaysPull                 SettingVariable `key:"rusticImageAlwaysPull" default:"false" meta:"label=Always Pull Rustic Image;type=boolean;keywords=rustic,backup,restore,image,pull,cache,helper;category=docker;description=Pull the selected Rustic image even when it exists locally"`
		RusticImageRegistry                   SettingVariable `key:"rusticImageRegistry" default:"docker.io" meta:"label=Rustic Image Registry;type=select;values=ghcr.io|docker.io;keywords=rustic,backup,restore,image,registry,ghcr,docker,hub,helper;category=docker;description=Container registry used to pull the Rustic image that runs backups"`
		UpdateCheckRegistry                   SettingVariable `key:"updateCheckRegistry" default:"auto" meta:"label=Update Check Registry;type=select;values=auto|ghcr.io|docker.io|public.ecr.aws;keywords=update,check,registry,ghcr,docker,hub,ecr,self,image,digest;category=docker;description=Registry queried when checking whether the Arcane image has a newer digest"`
		ScheduledPruneEnabled                 SettingVariable `key:"scheduledPruneEnabled" default:"false" meta:"label=Scheduled Prune Enabled;type=boolean;keywords=prune,cleanup,maintenance,schedule,automatic;category=jobschedule;description=Enable scheduled pruning of unused Docker resources"`
		ScheduledPruneInterval                SettingVariable `key:"scheduledPruneInterval" default:"0 0 * * *" meta:"label=Scheduled Prune Interval;type=cron;keywords=prune,cleanup,interval,minutes,schedule;category=jobschedule;description=How often to run scheduled prunes (cron expression)"`
		PruneContainerMode                    SettingVariable `key:"pruneContainerMode" default:"stopped" meta:"label=Prune Containers;type=select;values=none|stopped|olderThan;keywords=prune,containers,cleanup,maintenance,mode,older,stopped;category=docker;description=Select how containers should be pruned when the scheduled prune job runs"`
		PruneContainerUntil                   SettingVariable `key:"pruneContainerUntil" default:"" meta:"label=Container Age Filter;type=text;keywords=prune,containers,cleanup,maintenance,until,older,duration;category=docker;description=Duration threshold for scheduled container prune when mode is olderThan"`
		PruneImageMode                        SettingVariable `key:"pruneImageMode" default:"dangling" meta:"label=Prune Images;type=select;values=none|dangling|all|olderThan;keywords=prune,images,cleanup,maintenance,mode,dangling,all,older;category=docker;description=Select how images should be pruned when the scheduled prune job runs"`
		PruneImageUntil                       SettingVariable `key:"pruneImageUntil" default:"" meta:"label=Image Age Filter;type=text;keywords=prune,images,cleanup,maintenance,until,older,duration;category=docker;description=Duration threshold for scheduled image prune when mode is olderThan"`
		PruneInternalImages                   SettingVariable `key:"pruneInternalImages" default:"false" meta:"label=Prune Internal Images;type=boolean;keywords=prune,images,internal,tools,rustic,helper,cleanup;category=docker;description=Let prune remove the images Arcane uses for its own work, such as the tools and backup images"`
		PruneVolumeMode                       SettingVariable `key:"pruneVolumeMode" default:"none" meta:"label=Prune Volumes;type=select;values=none|anonymous|all;keywords=prune,volumes,cleanup,maintenance,mode,anonymous,named;category=docker;description=Select how volumes should be pruned when the scheduled prune job runs"`
		PruneNetworkMode                      SettingVariable `key:"pruneNetworkMode" default:"unused" meta:"label=Prune Networks;type=select;values=none|unused|olderThan;keywords=prune,networks,cleanup,maintenance,mode,unused,older;category=docker;description=Select how networks should be pruned when the scheduled prune job runs"`
		PruneNetworkUntil                     SettingVariable `key:"pruneNetworkUntil" default:"" meta:"label=Network Age Filter;type=text;keywords=prune,networks,cleanup,maintenance,until,older,duration;category=docker;description=Duration threshold for scheduled network prune when mode is olderThan"`
		PruneBuildCacheMode                   SettingVariable `key:"pruneBuildCacheMode" default:"none" meta:"label=Prune Build Cache;type=select;values=none|unused|all|olderThan;keywords=prune,build cache,cleanup,maintenance,mode,unused,all,older;category=docker;description=Select how build cache should be pruned when the scheduled prune job runs"`
		PruneBuildCacheUntil                  SettingVariable `key:"pruneBuildCacheUntil" default:"" meta:"label=Build Cache Age Filter;type=text;keywords=prune,build cache,cleanup,maintenance,until,older,duration;category=docker;description=Duration threshold for scheduled build cache prune when mode is olderThan"`
		AutoHealEnabled                       SettingVariable `key:"autoHealEnabled" default:"false" meta:"label=Auto Heal;type=boolean;keywords=auto,heal,health,restart,unhealthy,recovery,container,healthcheck;category=jobschedule;description=Automatically restart containers that become unhealthy"`
		AutoHealInterval                      SettingVariable `key:"autoHealInterval" default:"*/5 * * * *" meta:"label=Auto Heal Interval;type=cron;keywords=auto,heal,interval,frequency,schedule,health,jobs;description=How often to check container health (cron expression)" catmeta:"id=jobschedule"`
		AutoHealMode                          SettingVariable `key:"autoHealMode" default:"exclude" meta:"label=Auto Heal Mode;type=select;values=exclude|include;keywords=auto,heal,mode,include,exclude,opt,in,only,list;category=jobschedule;description=exclude heals every container except the listed ones. include only heals the listed containers and those labelled com.getarcaneapp.arcane.auto-heal=true"`
		AutoHealExcludedContainers            SettingVariable `key:"autoHealExcludedContainers" default:"" meta:"label=Auto Heal Containers;type=text;keywords=auto,heal,exclude,include,containers,ignore,skip,health,list;category=jobschedule;description=Comma-separated list of containers. Auto-heal skips them in exclude mode and only heals them in include mode"`
		AutoHealMaxRestarts                   SettingVariable `key:"autoHealMaxRestarts" default:"5" meta:"label=Auto Heal Max Restarts;type=integer;min=0;keywords=auto,heal,max,restarts,limit,loop,protection;category=jobschedule;description=Maximum auto-heal restarts per container within the restart window"`
		AutoHealRestartWindow                 SettingVariable `key:"autoHealRestartWindow" default:"30" meta:"label=Auto Heal Restart Window;type=integer;min=0;keywords=auto,heal,restart,window,minutes,cooldown,protection;category=jobschedule;description=Time window in minutes for counting auto-heal restarts"`
		VolumeHelperIdleTimeout               SettingVariable `key:"volumeHelperIdleTimeout" default:"10" meta:"label=Volume Helper Idle Timeout;type=integer;min=0;keywords=volume,workspace,helper,idle,timeout,cleanup,reaper,minutes;category=internal;description=Minutes a volume helper container may sit idle before automatic removal (0 disables)"`
		MaxImageUploadSize                    SettingVariable `key:"maxImageUploadSize" default:"500" meta:"label=Max Image Upload Size;type=integer;min=0;keywords=upload,size,limit,maximum,image,tar,file,megabytes,mb,storage;category=storage;description=Maximum size in MB for image archive uploads"`
		GitSyncMaxFiles                       SettingVariable `key:"gitSyncMaxFiles,authrequired" default:"500" meta:"label=Git Sync Max Files;type=integer;min=0;keywords=git,sync,files,limit,repository,compose,gitops;category=storage;description=Maximum number of repository files copied during a Git sync. Set 0 to disable the agent cap"`
		GitSyncMaxTotalSizeMb                 SettingVariable `key:"gitSyncMaxTotalSizeMb,authrequired" default:"50" meta:"label=Git Sync Max Total Size (MB);type=integer;min=0;keywords=git,sync,size,limit,repository,compose,gitops,mb;category=storage;description=Maximum combined size in MB for files copied during a Git sync. Set 0 to disable the agent cap"`
		GitSyncMaxBinarySizeMb                SettingVariable `key:"gitSyncMaxBinarySizeMb,authrequired" default:"10" meta:"label=Git Sync Max Binary Size (MB);type=integer;min=0;keywords=git,sync,binary,size,limit,repository,compose,gitops,mb;category=storage;description=Maximum size in MB for a single binary file copied during a Git sync. Set 0 to disable the agent cap"`
		UnmanagedBackupRetentionDays          SettingVariable `key:"unmanagedBackupRetentionDays" default:"7" meta:"label=Unmanaged Backup Retention;type=integer;min=0;max=3650;keywords=backups,volumes,retention,days,cleanup,orphaned,deleted,safety,storage;category=storage;description=Delete safety backups and backups of deleted volumes or schedules this many days after they stop being managed. Set 0 to keep them indefinitely."`
		ProjectScanMaxDepth                   SettingVariable `key:"projectScanMaxDepth" default:"3" meta:"label=Project Scan Max Depth;type=integer;min=1;keywords=projects,scan,depth,discovery,directory;category=internal;description=Maximum directory depth searched when discovering projects"`
		ProjectScanSkipDirs                   SettingVariable `key:"projectScanSkipDirs" default:".git,node_modules,vendor,.venv,venv,__pycache__,.cache,dist,build,target,.next,.nuxt,.svelte-kit" meta:"label=Project Scan Skipped Directories;type=text;keywords=projects,scan,skip,ignore,directories,discovery,workspace;category=internal;description=Comma-separated directory names skipped during project discovery and workspace listing"`
		ProjectWorkspaceMaxDepth              SettingVariable `key:"projectWorkspaceMaxDepth" default:"20" meta:"label=Project Workspace Max Depth;type=integer;min=1;keywords=projects,workspace,depth,files,tree;category=internal;description=Maximum directory depth listed in the project workspace"`
		ProjectWorkspaceMaxEntries            SettingVariable `key:"projectWorkspaceMaxEntries" default:"2000" meta:"label=Project Workspace Max Entries;type=integer;min=1;keywords=projects,workspace,entries,files,limit;category=internal;description=Maximum number of entries listed in the project workspace"`
		ProjectWorkspaceMaxFileSizeMb         SettingVariable `key:"projectWorkspaceMaxFileSizeMb,authrequired" default:"10" meta:"label=Project Workspace Max File Size (MB);type=integer;min=1;keywords=projects,workspace,file,size,limit,upload,editor;category=internal;description=Largest project workspace file that can be viewed, edited, or uploaded"`
		VolumeWorkspaceMaxEntries             SettingVariable `key:"volumeWorkspaceMaxEntries" default:"10000" meta:"label=Volume Workspace Max Entries;type=integer;min=1;keywords=volumes,workspace,entries,files,limit;category=internal;description=Maximum number of entries listed per folder in the volume workspace"`
		VolumeWorkspaceMaxFileSizeMb          SettingVariable `key:"volumeWorkspaceMaxFileSizeMb,authrequired" default:"10" meta:"label=Volume Workspace Max File Size (MB);type=integer;min=1;keywords=volumes,workspace,file,size,limit,upload,editor;category=internal;description=Largest volume workspace file that can be viewed, edited, or uploaded"`
		GpuMonitoringEnabled                  SettingVariable `key:"gpuMonitoringEnabled" default:"false" meta:"label=GPU Monitoring;type=boolean;keywords=gpu,monitoring,vram,nvidia,amd,intel,stats;category=internal;description=Report GPU VRAM usage in system stats"`
		GpuType                               SettingVariable `key:"gpuType" default:"auto" meta:"label=GPU Type;type=select;values=auto|nvidia|amd|intel;keywords=gpu,type,vendor,nvidia,amd,intel;category=internal;description=GPU vendor to monitor, or auto to detect it"`
		AnalyticsEnabled                      SettingVariable `key:"analyticsEnabled,manager" default:"true" meta:"label=Anonymous Analytics;type=boolean;keywords=analytics,telemetry,heartbeat,usage,anonymous;category=internal;description=Send an anonymous usage heartbeat"`
		UpdateCheckEnabled                    SettingVariable `key:"updateCheckEnabled,manager" default:"true" meta:"label=Update Check;type=boolean;keywords=update,check,version,release,upgrade;category=internal;description=Check for new Arcane releases"`
		DockerHost                            SettingVariable `key:"dockerHost,authrequired" env:"DOCKER_HOST" default:"unix:///var/run/docker.sock" meta:"label=Docker Host;type=text;keywords=docker,host,daemon,socket,unix,remote;category=internal;description=URI for Docker daemon"`
		BuildProvider                         SettingVariable `key:"buildProvider,authrequired" default:"local" meta:"label=Build Provider;type=select;values=local|depot;keywords=build,buildkit,depot,provider,remote,local;category=build;description=Default build provider (local or depot)" catmeta:"id=build;title=Build;icon=code;url=/settings/builds;description=Configure BuildKit and Depot build settings"`
		BuildHistoryRetentionDays             SettingVariable `key:"buildHistoryRetentionDays,authrequired" default:"30" meta:"label=Build History Retention;type=integer;min=0;keywords=build,history,retention,days,cleanup,image;category=build;description=Delete completed and failed image build records older than this many days. Set 0 to disable age-based cleanup."`
		BuildDefaultPlatforms                 SettingVariable `key:"buildDefaultPlatforms,authrequired" default:"" meta:"label=Default Platforms;type=text;keywords=build,platforms,architecture;category=build;description=Comma-separated target platforms for manual builds"`
		BuildDefaultPull                      SettingVariable `key:"buildDefaultPull,authrequired" default:"false" meta:"label=Pull Base Images;type=boolean;keywords=build,pull;category=build;description=Pull base images by default for manual builds"`
		BuildDefaultNoCache                   SettingVariable `key:"buildDefaultNoCache,authrequired" default:"false" meta:"label=No Cache;type=boolean;keywords=build,cache;category=build;description=Disable layer caching by default for manual builds"`
		BuildsDirectory                       SettingVariable `key:"buildsDirectory,authrequired" default:"/builds" meta:"label=Builds Directory;type=text;keywords=builds,directory,path,workspace,context;category=build;description=Root directory for manual build workspaces"`
		BuildTimeout                          SettingVariable `key:"buildTimeout" default:"1800" meta:"label=Build Timeout;type=integer;min=0;keywords=build,timeout,seconds,buildkit;category=build;description=Timeout for BuildKit builds in seconds"`
		DepotProjectId                        SettingVariable `key:"depotProjectId,authrequired" default:"" meta:"label=Depot Project ID;type=text;keywords=depot,project,id,build,provider;category=build;description=Depot project identifier"`
		DepotToken                            SettingVariable `key:"depotToken,sensitive" default:"" meta:"label=Depot Token;type=password;keywords=depot,token,api,secret,build,provider;category=build;description=Depot API token"`
		AuthLocalEnabled                      SettingVariable `key:"authLocalEnabled,public,manager" default:"true" meta:"label=Local Authentication;type=boolean;keywords=local,auth,authentication,username,password,login,credentials;category=authentication;description=Enable local username/password authentication" catmeta:"id=authentication;title=Authentication;icon=lock;url=/system/authentication;description=Manage authentication providers, password policy, and session behavior"`
		AuthSessionTimeout                    SettingVariable `key:"authSessionTimeout,manager" default:"1440" meta:"label=Session Timeout;type=integer;min=0;keywords=session,timeout,expire,duration,lifetime,minutes,logout;category=authentication;description=How long user sessions remain active"`
		AuthPasswordMinLength                 SettingVariable `key:"authPasswordMinLength,authrequired,manager" default:"12" meta:"label=Minimum Password Length;type=integer;min=8;max=128;keywords=password,policy,length,minimum,characters,strength,security;category=authentication;description=Minimum number of characters a password must contain"`
		AuthPasswordRequireUppercase          SettingVariable `key:"authPasswordRequireUppercase,authrequired,manager" default:"true" meta:"label=Require Uppercase Letter;type=boolean;keywords=password,policy,uppercase,capital,letter,complexity,security;category=authentication;description=Require at least one uppercase letter in passwords"`
		AuthPasswordRequireLowercase          SettingVariable `key:"authPasswordRequireLowercase,authrequired,manager" default:"true" meta:"label=Require Lowercase Letter;type=boolean;keywords=password,policy,lowercase,letter,complexity,security;category=authentication;description=Require at least one lowercase letter in passwords"`
		AuthPasswordRequireNumber             SettingVariable `key:"authPasswordRequireNumber,authrequired,manager" default:"true" meta:"label=Require Number;type=boolean;keywords=password,policy,number,digit,complexity,security;category=authentication;description=Require at least one number in passwords"`
		AuthPasswordRequireSymbol             SettingVariable `key:"authPasswordRequireSymbol,authrequired,manager" default:"true" meta:"label=Require Symbol;type=boolean;keywords=password,policy,symbol,special,character,complexity,security;category=authentication;description=Require at least one symbol in passwords"`
		HstsEnabled                           SettingVariable `key:"hstsEnabled,manager" default:"false" meta:"label=HTTP Strict Transport Security;type=boolean;keywords=hsts,strict,transport,security,https,tls,header;category=authentication;description=Send the Strict-Transport-Security header on HTTPS responses"`
		FeatureVulnerabilityManagementEnabled SettingVariable `key:"featureVulnerabilityManagementEnabled,public" default:"true" meta:"label=Vulnerability management;type=boolean;keywords=features,vulnerability,security,scan,enable,disable;category=general;description=Enable vulnerability management for this agent. Disabling retains reports and configuration and leaves standalone image patching available"`
		DockerDiskUsageEnabled                SettingVariable `key:"dockerDiskUsageEnabled,public" default:"true" meta:"label=Docker Disk Usage;type=boolean;keywords=features,docker,disk,usage,volume,prune;category=general;description=Calculate reclaimable space and volume sizes. Defaults to off on QNAP Docker"`
		ContainerStatsEnabled                 SettingVariable `key:"containerStatsEnabled,public" default:"true" meta:"label=Container Stats;type=boolean;keywords=features,container,stats,cpu,memory,network;category=general;description=Collect container resource usage for live views and metrics. Defaults to off on QNAP Docker"`
		FeatureSwarmEnabled                   SettingVariable `key:"featureSwarmEnabled,public" default:"false" meta:"label=Docker Swarm;type=boolean;keywords=features,swarm,cluster,stacks,services,nodes,enable,disable;category=general;description=Show Docker Swarm for this agent. An active swarm cluster keeps it enabled"`
		VulnerabilityScanEnabled              SettingVariable `key:"vulnerabilityScanEnabled" default:"false" meta:"label=Scheduled Vulnerability Scan;type=boolean;keywords=vulnerability,scan,security,trivy,schedule,automatic,cve;category=security;description=Enable scheduled vulnerability scanning of all Docker images" catmeta:"id=security;title=Security;icon=shield;url=/settings/security;description=Configure vulnerability scanning and runtime security settings"`
		VulnerabilityScanInterval             SettingVariable `key:"vulnerabilityScanInterval" default:"0 0 * * *" meta:"label=Vulnerability Scan Interval;type=cron;keywords=vulnerability,scan,interval,schedule,frequency,trivy,cve;category=security;description=How often to run scheduled vulnerability scans (cron expression)"`
		VulnerabilityRiskAlertThreshold       SettingVariable `key:"vulnerabilityRiskAlertThreshold" default:"0" meta:"label=Risk Score Threshold;type=integer;min=0;max=100;keywords=vulnerability,risk,score,alert,threshold,notifications,security;category=security;description=Risk score that triggers an alert after a scheduled vulnerability scan. Set 0 to disable."`
		VulnerabilityThreatIntelEnabled       SettingVariable `key:"vulnerabilityThreatIntelEnabled" default:"true" meta:"label=Threat Intelligence;type=boolean;keywords=kev,cisa,epss,first,exploit,threat,intel,risk,airgap,offline,security;category=security;description=Fetch the CISA KEV catalog and FIRST EPSS scores to prioritize exploited vulnerabilities. Disable for air-gapped installs."`
		VulnerabilityUpdateGateEnabled        SettingVariable `key:"vulnerabilityUpdateGateEnabled" default:"false" meta:"label=Scan Images Before Updating;type=boolean;keywords=vulnerability,scan,update,gate,block,trivy,cve,security;category=security;description=Scan each updated image with Trivy and block the update when it exceeds the vulnerability limits"`
		VulnerabilityUpdateGateMaxCritical    SettingVariable `key:"vulnerabilityUpdateGateMaxCritical" default:"0" meta:"label=Maximum Critical Vulnerabilities;type=integer;min=-1;keywords=vulnerability,update,gate,critical,limit,threshold,security;category=security;description=Highest number of critical vulnerabilities an update may contain (-1 = no limit)"`
		VulnerabilityUpdateGateMaxHigh        SettingVariable `key:"vulnerabilityUpdateGateMaxHigh" default:"-1" meta:"label=Maximum High Vulnerabilities;type=integer;min=-1;keywords=vulnerability,update,gate,high,limit,threshold,security;category=security;description=Highest number of high vulnerabilities an update may contain (-1 = no limit)"`
		VulnerabilityUpdateGateMaxMedium      SettingVariable `key:"vulnerabilityUpdateGateMaxMedium" default:"-1" meta:"label=Maximum Medium Vulnerabilities;type=integer;min=-1;keywords=vulnerability,update,gate,medium,limit,threshold,security;category=security;description=Highest number of medium vulnerabilities an update may contain (-1 = no limit)"`
		VulnerabilityUpdateGateMaxLow         SettingVariable `key:"vulnerabilityUpdateGateMaxLow" default:"-1" meta:"label=Maximum Low Vulnerabilities;type=integer;min=-1;keywords=vulnerability,update,gate,low,limit,threshold,security;category=security;description=Highest number of low vulnerabilities an update may contain (-1 = no limit)"`
		TrivyDbRegistry                       SettingVariable `key:"trivyDbRegistry" default:"ghcr.io" meta:"label=Trivy DB Registry;type=select;values=ghcr.io|docker.io;keywords=trivy,db,java-db,checks,registry,ghcr,docker,hub,vulnerability,security,scanner;category=security;description=Container registry used to pull the Trivy vulnerability database artifacts"`
		TrivyNetwork                          SettingVariable `key:"trivyNetwork" default:"" meta:"label=Trivy Network;type=text;keywords=trivy,network,mode,bridge,host,none,scanner,vulnerability,security;category=security;description=Docker network mode/network name used for Trivy scan containers. Leave empty to inherit Arcane's network automatically."`
		TrivySecurityOpts                     SettingVariable `key:"trivySecurityOpts" default:"" meta:"label=Trivy Security Options;type=textarea;keywords=trivy,security,opt,security_opt,selinux,labels,apparmor,scanner;category=security;description=Docker security options applied to Trivy scan containers. Use commas or new lines to separate entries (for example: label=disable)"`
		TrivyPrivileged                       SettingVariable `key:"trivyPrivileged" default:"false" meta:"label=Trivy Privileged;type=boolean;keywords=trivy,privileged,security,selinux,scanner;category=security;description=Run Trivy scan containers in privileged mode when required by the host security policy"`
		TrivyResourceLimitsEnabled            SettingVariable `key:"trivyResourceLimitsEnabled" default:"true" meta:"label=Trivy Resource Limits;type=boolean;keywords=trivy,resources,limits,cpu,memory,ram,security,scan;category=security;description=Enable CPU and memory limits for Trivy scan containers"`
		TrivyCpuLimit                         SettingVariable `key:"trivyCpuLimit" default:"1" meta:"label=Trivy CPU Limit (cores);type=number;min=0;keywords=trivy,cpu,cores,limit,scanner,resources;category=security;description=Maximum CPU cores for Trivy scan containers (supports decimals, e.g. 1.5). Set 0 to disable CPU limit"`
		TrivyMemoryLimitMb                    SettingVariable `key:"trivyMemoryLimitMb" default:"0" meta:"label=Trivy Memory Limit (MB);type=integer;min=0;keywords=trivy,memory,ram,mb,limit,scanner,resources;category=security;description=Maximum memory for Trivy scan containers in MB. Set 0 to disable memory limit"`
		TrivyConcurrentScanContainers         SettingVariable `key:"trivyConcurrentScanContainers" default:"1" meta:"label=Trivy Concurrent Scan Containers;type=integer;min=1;keywords=trivy,concurrent,scan,containers,parallel,workers,limit,security;category=security;description=Maximum number of concurrent Trivy scan containers for manual and scheduled scans. Minimum 1"`
		TrivyConfig                           SettingVariable `key:"trivyConfig" default:"" meta:"label=Trivy Config (YAML);type=textarea;keywords=trivy,config,yaml,configuration,scanner,settings;category=security;description=Trivy configuration file content in YAML format"`
		TrivyIgnore                           SettingVariable `key:"trivyIgnore" default:"" meta:"label=.trivyignore;type=textarea;keywords=trivy,ignore,ignorefile,vulnerabilities,exceptions,exclusions;category=security;description=Trivy ignore file content - one vulnerability ID per line"`
		TrivyServerEnabled                    SettingVariable `key:"trivyServerEnabled" default:"false" meta:"label=Trivy Client/Server Mode;type=boolean;keywords=trivy,server,client,remote,scanner,vulnerability,security,armv7,32bit;category=security;description=Scan against a remote Trivy server instead of downloading the vulnerability database locally. Recommended for 32-bit hosts (arm/v7) where the local DB cannot be memory-mapped."`
		TrivyServerUrl                        SettingVariable `key:"trivyServerUrl" default:"" meta:"label=Trivy Server URL;type=text;keywords=trivy,server,url,remote,scanner,vulnerability,security;category=security;description=URL of the remote Trivy server (e.g. http://trivy.example.com:4954). Used when client/server mode is enabled."`
		TrivyServerToken                      SettingVariable `key:"trivyServerToken,sensitive" default:"" meta:"label=Trivy Server Token;type=password;keywords=trivy,server,token,auth,remote,scanner,security;category=security;description=Optional authentication token sent to the remote Trivy server. Leave empty if the server requires no token."`
		TrivyIgnoreUnfixed                    SettingVariable `key:"trivyIgnoreUnfixed,public" default:"true" meta:"label=Only Report Fixable Vulnerabilities;type=boolean;keywords=trivy,fixable,unfixed,ignore,vulnerability,security,noise,fixes;category=security;description=Only report vulnerabilities that have a known fix available. Reduces noise from vulnerabilities you cannot act on."`
		ImagePatchSuffix                      SettingVariable `key:"imagePatchSuffix" default:"patched" meta:"label=Patched Image Tag Suffix;type=text;keywords=patch,copa,copacetic,image,tag,suffix,vulnerability,security;category=security;description=Suffix appended to the source tag when patching an image"`
		ImagePatchTimeoutSec                  SettingVariable `key:"imagePatchTimeoutSec" default:"600" meta:"label=Image Patch Timeout (seconds);type=integer;min=0;keywords=patch,copa,copacetic,image,timeout,seconds,buildkit,security;category=security;description=Timeout for a single image patch operation in seconds"`
		ImagePatchAllPlatforms                SettingVariable `key:"imagePatchAllPlatforms" default:"false" meta:"label=Patch All Platforms;type=boolean;keywords=patch,copa,copacetic,image,platform,architecture,multi,arch,security;category=security;description=Patch every platform in a multi-platform image instead of only the platform this server runs on"`
		ImageAutoPatchEnabled                 SettingVariable `key:"imageAutoPatchEnabled" default:"false" meta:"label=Scheduled Image Patching;type=boolean;keywords=patch,copa,copacetic,image,automatic,schedule,vulnerability,security,cve;category=jobschedule;description=Automatically patch images whose latest vulnerability scan found fixable OS package vulnerabilities"`
		ImageAutoPatchRefresh                 SettingVariable `key:"imageAutoPatchRefresh" default:"false" meta:"label=Refresh Upstream Images;type=boolean;keywords=patch,image,upstream;category=jobschedule;description=Check recorded patch sources for upstream changes before scheduled patching"`
		ImageAutoPatchDeploy                  SettingVariable `key:"imageAutoPatchDeploy" default:"false" meta:"label=Deploy Patched Images;type=boolean;keywords=patch,image,compose;category=jobschedule;description=Deploy verified scheduled patches to running containers and Compose services"`
		ImageAutoPatchApproval                SettingVariable `key:"imageAutoPatchApproval" default:"false" meta:"label=Require Patch Approval;type=boolean;keywords=patch,image,approve;category=jobschedule;description=Wait for approval before deploying verified images"`
		ImageAutoPatchProjects                SettingVariable `key:"imageAutoPatchProjects" default:"{}" meta:"label=Project Patch Policies;type=text;keywords=patch,image,project;category=jobschedule;description=Deployment policy overrides by Compose project name"`
		ImageAutoPatchSources                 SettingVariable `key:"imageAutoPatchSources" default:"" meta:"label=Patch Automation Sources;type=text;keywords=patch,image,upstream;category=jobschedule;description=Comma-separated source image references for automatic refresh and deployment"`
		ImageAutoPatchInterval                SettingVariable `key:"imageAutoPatchInterval" default:"0 3 * * *" meta:"label=Image Patch Interval;type=cron;keywords=patch,copa,copacetic,image,interval,schedule,frequency,cron,security;category=jobschedule;description=How often to run scheduled image patching (cron expression)"`
		LifecycleEnabled                      SettingVariable `key:"lifecycleEnabled,authrequired" default:"false" meta:"label=Enable Lifecycle Hooks;type=boolean;keywords=lifecycle,hook,hooks,pre-deploy,script,gitops,sops,secrets;category=security;description=Allow GitOps syncs to configure pre-deploy lifecycle scripts. Disabled by default because scripts are repo-trusted code that runs on every deploy"`
		LifecycleDefaultRunnerImage           SettingVariable `key:"lifecycleDefaultRunnerImage,authrequired" default:"alpine:latest" meta:"label=Lifecycle Hook Runner Image;type=text;keywords=lifecycle,hook,runner,image,container,pre-deploy,script,gitops;category=security;description=Default container image used to run GitOps pre-deploy lifecycle scripts when a sync does not override it"`
		LifecycleMaxTimeoutSec                SettingVariable `key:"lifecycleMaxTimeoutSec" default:"300" meta:"label=Lifecycle Hook Max Timeout (seconds);type=integer;min=0;keywords=lifecycle,hook,timeout,seconds,limit,maximum,script,pre-deploy;category=security;description=Maximum allowed timeout for lifecycle scripts in seconds"`
		OidcEnabled                           SettingVariable `key:"oidcEnabled,public,manager" default:"false" meta:"label=OIDC Authentication;type=boolean;keywords=oidc,openid,connect,sso,oauth,external,provider,federation;category=authentication;description=Enable OpenID Connect (OIDC) authentication"`
		OidcClientId                          SettingVariable `key:"oidcClientId,authrequired,manager" default:"" meta:"label=OIDC Client ID;type=text;keywords=oidc,client,id,oauth,openid;category=authentication;description=OIDC provider client ID"`
		OidcClientSecret                      SettingVariable `key:"oidcClientSecret,sensitive,manager" default:"" meta:"label=OIDC Client Secret;type=password;keywords=oidc,client,secret,oauth,openid;category=authentication;description=OIDC provider client secret"`
		OidcIssuerUrl                         SettingVariable `key:"oidcIssuerUrl,authrequired,manager" default:"" meta:"label=OIDC Issuer URL;type=text;keywords=oidc,issuer,url,oauth,openid,provider;category=authentication;description=OIDC provider issuer URL"`
		OidcAuthorizationEndpoint             SettingVariable `key:"oidcAuthorizationEndpoint,manager" default:"" meta:"label=OIDC Authorization Endpoint;type=text;keywords=oidc,authorization,endpoint,oauth,openid;category=authentication;description=Override OIDC authorization endpoint"`
		OidcTokenEndpoint                     SettingVariable `key:"oidcTokenEndpoint,manager" default:"" meta:"label=OIDC Token Endpoint;type=text;keywords=oidc,token,endpoint,oauth,openid;category=authentication;description=Override OIDC token endpoint"`
		OidcUserinfoEndpoint                  SettingVariable `key:"oidcUserinfoEndpoint,manager" default:"" meta:"label=OIDC Userinfo Endpoint;type=text;keywords=oidc,userinfo,endpoint,oauth,openid;category=authentication;description=Override OIDC userinfo endpoint"`
		OidcJwksEndpoint                      SettingVariable `key:"oidcJwksEndpoint,manager" default:"" meta:"label=OIDC JWKS Endpoint;type=text;keywords=oidc,jwks,keys,endpoint,oauth,openid;category=authentication;description=Override OIDC JWKS endpoint"`
		OidcDeviceAuthorizationEndpoint       SettingVariable `key:"oidcDeviceAuthorizationEndpoint,manager" default:"" meta:"label=OIDC Device Authorization Endpoint;type=text;keywords=oidc,device,authorization,endpoint,oauth,openid,cli;category=authentication;description=Override OIDC device authorization endpoint for CLI authentication"`
		OidcScopes                            SettingVariable `key:"oidcScopes,authrequired,manager" default:"openid email profile" meta:"label=OIDC Scopes;type=text;keywords=oidc,scopes,oauth,openid,permissions;category=authentication;description=OIDC scopes to request"`
		OidcGroupsClaim                       SettingVariable `key:"oidcGroupsClaim,authrequired,manager" default:"groups" meta:"label=OIDC Groups Claim;type=text;keywords=oidc,groups,claim,role,mapping,rbac;category=authentication;description=Claim name to read group memberships from for role mapping"`
		OidcPictureClaim                      SettingVariable `key:"oidcPictureClaim,manager" default:"picture" meta:"label=OIDC Picture Claim;type=text;keywords=oidc,picture,claim,profile,avatar;category=authentication;description=Claim name to read the profile picture URL from"`
		OidcSkipTlsVerify                     SettingVariable `key:"oidcSkipTlsVerify,authrequired,manager" default:"false" meta:"label=OIDC Skip TLS Verify;type=boolean;keywords=oidc,tls,verify,skip,insecure;category=authentication;description=Skip TLS verification for OIDC provider"`
		OidcAutoRedirectToProvider            SettingVariable `key:"oidcAutoRedirectToProvider,public,manager" default:"false" meta:"label=OIDC Auto Redirect;type=boolean;keywords=oidc,auto,redirect,automatic,login,provider,sso;category=authentication;description=Automatically redirect to OIDC provider on login page"`
		OidcMergeAccounts                     SettingVariable `key:"oidcMergeAccounts,authrequired,manager" default:"false" meta:"label=OIDC Account Merging;type=boolean;keywords=oidc,merge,link,accounts,email,match,existing,users,combine;category=authentication;description=Allow OIDC logins to merge with existing accounts by email"`
		OidcProviderName                      SettingVariable `key:"oidcProviderName,public,manager" default:"" meta:"label=OIDC Provider Name;type=text;keywords=oidc,provider,name,display,label,sso;category=authentication;description=Custom name for the OIDC provider (e.g., Authentik, Keycloak)"`
		OidcProviderLogoUrl                   SettingVariable `key:"oidcProviderLogoUrl,public,manager" default:"" meta:"label=OIDC Provider Logo URL;type=text;keywords=oidc,provider,logo,url,image,icon,sso;category=authentication;description=Custom logo URL for the OIDC provider"`
		OidcMobileRedirectUris                SettingVariable `key:"oidcMobileRedirectUris,manager" default:"arcane-mobile://oidc-callback" meta:"label=OIDC Mobile Redirect URIs;type=text;keywords=oidc,mobile,redirect,uri,callback,scheme,ios,android,native;category=authentication;description=Comma-separated allowlist of native app redirect URIs (e.g., arcane-mobile://oidc-callback)"`
		LdapEnabled                           SettingVariable `key:"ldapEnabled,public,manager" default:"false" meta:"label=LDAP Authentication;type=boolean;keywords=ldap,active,directory,ad,sync,users,groups,directory;category=authentication;description=Enable LDAP user sync and sign-in"`
		LdapUrl                               SettingVariable `key:"ldapUrl,manager" default:"" meta:"label=LDAP URL;type=text;keywords=ldap,url,server,host,ldaps;category=authentication;description=LDAP server URL, for example ldaps://ldap.example.com:636"`
		LdapBindDn                            SettingVariable `key:"ldapBindDn,manager" default:"" meta:"label=LDAP Bind DN;type=text;keywords=ldap,bind,dn,service,account;category=authentication;description=Distinguished name of the service account used to read the directory"`
		LdapBindPassword                      SettingVariable `key:"ldapBindPassword,sensitive,manager" default:"" meta:"label=LDAP Bind Password;type=password;keywords=ldap,bind,password,service,account,secret;category=authentication;description=Password of the LDAP service account"`
		LdapBase                              SettingVariable `key:"ldapBase,manager" default:"" meta:"label=LDAP Base DN;type=text;keywords=ldap,base,dn,search,root;category=authentication;description=Base DN to search for users and groups"`
		LdapUserSearchFilter                  SettingVariable `key:"ldapUserSearchFilter,manager" default:"(objectClass=person)" meta:"label=LDAP User Search Filter;type=text;keywords=ldap,user,search,filter;category=authentication;description=Filter that selects the users to sync"`
		LdapUserGroupSearchFilter             SettingVariable `key:"ldapUserGroupSearchFilter,manager" default:"(objectClass=groupOfNames)" meta:"label=LDAP Group Search Filter;type=text;keywords=ldap,group,search,filter;category=authentication;description=Filter that selects the groups to sync"`
		LdapSkipCertVerify                    SettingVariable `key:"ldapSkipCertVerify,manager" default:"false" meta:"label=LDAP Skip Certificate Verification;type=boolean;keywords=ldap,tls,certificate,verify,skip,insecure;category=authentication;description=Skip TLS certificate verification for the LDAP server"`
		LdapStartTls                          SettingVariable `key:"ldapStartTls,manager" default:"true" meta:"label=LDAP StartTLS;type=boolean;keywords=ldap,tls,starttls,encryption,plaintext;category=authentication;description=Upgrade ldap:// connections to TLS before sending credentials"`
		LdapAttributeUserUniqueIdentifier     SettingVariable `key:"ldapAttributeUserUniqueIdentifier,manager" default:"" meta:"label=LDAP User Unique Identifier Attribute;type=text;keywords=ldap,attribute,user,unique,identifier,uuid,objectguid,entryuuid;category=authentication;description=User attribute that uniquely and permanently identifies a user"`
		LdapAttributeUserUsername             SettingVariable `key:"ldapAttributeUserUsername,manager" default:"" meta:"label=LDAP Username Attribute;type=text;keywords=ldap,attribute,user,username,uid,samaccountname;category=authentication;description=User attribute that holds the username"`
		LdapAttributeUserEmail                SettingVariable `key:"ldapAttributeUserEmail,manager" default:"" meta:"label=LDAP Email Attribute;type=text;keywords=ldap,attribute,user,email,mail;category=authentication;description=User attribute that holds the email address"`
		LdapAttributeUserDisplayName          SettingVariable `key:"ldapAttributeUserDisplayName,manager" default:"cn" meta:"label=LDAP Display Name Attribute;type=text;keywords=ldap,attribute,user,display,name,cn;category=authentication;description=User attribute that holds the display name"`
		LdapAttributeUserProfilePicture       SettingVariable `key:"ldapAttributeUserProfilePicture,manager" default:"" meta:"label=LDAP Profile Picture Attribute;type=text;keywords=ldap,attribute,user,profile,picture,avatar,jpegphoto,thumbnailphoto;category=authentication;description=User attribute that holds a profile picture URL or image data"`
		LdapAttributeGroupMember              SettingVariable `key:"ldapAttributeGroupMember,manager" default:"member" meta:"label=LDAP Group Member Attribute;type=text;keywords=ldap,attribute,group,member,memberuid;category=authentication;description=Group attribute that lists its members"`
		LdapAttributeGroupName                SettingVariable `key:"ldapAttributeGroupName,manager" default:"" meta:"label=LDAP Group Name Attribute;type=text;keywords=ldap,attribute,group,name,cn;category=authentication;description=Group attribute matched against role mappings"`
		LdapSoftDeleteUsers                   SettingVariable `key:"ldapSoftDeleteUsers,manager" default:"true" meta:"label=LDAP Soft Delete Users;type=boolean;keywords=ldap,soft,delete,disable,users,removed;category=authentication;description=Disable users removed from the directory instead of deleting them"`
		ScimEnabled                           SettingVariable `key:"scimEnabled,authrequired,manager" default:"false" meta:"label=SCIM Provisioning;type=boolean;keywords=scim,provisioning,okta,entra,azure,authentik,keycloak,sync,users,idp;category=authentication;description=Let an identity provider create, update, deactivate, and delete users over SCIM 2.0"`
		ProviderRefreshEnabled                SettingVariable `key:"providerRefreshEnabled,manager" default:"true" meta:"label=Scheduled Provider Refresh;type=boolean;keywords=secret,provider,refresh,schedule,infisical,vault,doppler,rotate;category=providers;description=Refetch secret provider values on a schedule" catmeta:"id=providers;title=Providers;icon=apikey;url=/variables/providers;description=Pull secrets from external secrets managers"`
		ProviderRefreshInterval               SettingVariable `key:"providerRefreshInterval,manager" default:"0 * * * *" meta:"label=Provider Refresh Interval;type=cron;keywords=secret,provider,refresh,interval,schedule,cron;category=providers;description=How often to refetch secret provider values (cron expression)"`
		LdapSyncInterval                      SettingVariable `key:"ldapSyncInterval,manager" default:"0 * * * *" meta:"label=LDAP Sync Interval;type=cron;keywords=ldap,sync,interval,schedule,cron;category=authentication;description=How often to sync users from LDAP (cron expression)"`
		NotificationsCategoryPlaceholder      SettingVariable `key:"notificationsCategory,internal" default:"" meta:"label=Notifications;type=internal;keywords=notifications,alerts,email,discord,webhooks,events,messages;category=notifications;description=Configure notification providers and alerts" catmeta:"id=notifications;title=Notifications;icon=bell;url=/system/notifications;description=Configure email and Discord notifications for container and image updates"`

		ApnsEnabled                      SettingVariable `key:"apnsEnabled,authrequired,manager" default:"false" meta:"label=Mobile Push Notifications;type=boolean;keywords=apns,push,mobile,ios,notifications,relay;category=notifications;description=Let users receive native push notifications in the Arcane mobile app"`
		NotificationsIncludeReleaseLinks SettingVariable `key:"notificationsIncludeReleaseLinks,authrequired,manager" default:"true" meta:"label=Include Release Notes Links;type=boolean;keywords=release,notes,changelog,github,source,notifications,image,update;category=notifications;description=Add a link to the image's release notes in image update notifications"`
		ApnsChannelID                    SettingVariable `key:"apnsChannelId,internal" default:""`
		ApnsSigningKey                   SettingVariable `key:"apnsSigningKey,internal,sensitive" default:""`

		BrowserSessionSigningKey   SettingVariable `key:"browserSessionSigningKey,internal,sensitive" default:""`
		JwtSigningKeySeed          SettingVariable `key:"jwtSigningKeySeed,internal,sensitive" default:""`
		InstanceID                 SettingVariable `key:"instanceId,internal" default:""`
		CustomLogoHash             SettingVariable `key:"customLogoHash,internal,public,manager" default:""`
		CustomLogoFullHash         SettingVariable `key:"customLogoFullHash,internal,public,manager" default:""`
		CustomFaviconHash          SettingVariable `key:"customFaviconHash,internal,public,manager" default:""`
		CustomPwaIconHash          SettingVariable `key:"customPwaIconHash,internal,public,manager" default:""`
		SensitiveSettingsEncrypted SettingVariable `key:"sensitiveSettingsEncrypted,internal" default:""`
		UsersCategoryPlaceholder   SettingVariable `key:"usersCategory,internal" default:"" meta:"label=Users;type=internal;keywords=users,accounts,management,admin,access,permissions,roles;category=users;description=Manage user accounts and permissions" catmeta:"id=users;title=Users;icon=user;url=/system/users;description=Manage user accounts and access control"`
		ApiKeysCategoryPlaceholder SettingVariable `key:"apiKeysCategory,internal" default:"" meta:"label=API Keys;type=internal;keywords=api,keys,tokens,authentication,access,programmatic,integration;category=apikeys;description=Manage API keys for programmatic access" catmeta:"id=apikeys;title=API Keys;icon=apikey;url=/system/api-keys;description=Create and manage API keys for programmatic access to Arcane"`

		S3DestinationsCategoryPlaceholder SettingVariable `key:"s3DestinationsCategory,internal" default:"" meta:"label=Remote Destinations;type=internal;keywords=s3,sftp,ssh,google,drive,storage,backup,aws,minio,backblaze,hetzner;category=remotedestinations;description=Manage S3, SFTP and Google Drive backup destinations" catmeta:"id=remotedestinations;title=Remote Destinations;icon=remoteenvironment;url=/system/backups/destinations;description=Create and manage S3, SFTP and Google Drive backup destinations"`

		SystemBackupsCategoryPlaceholder SettingVariable `key:"systemBackupsCategory,internal" default:"" meta:"label=Backups;type=internal;keywords=backup,recovery,restore,configuration,secrets;category=systembackups;description=Back up and restore this Arcane instance" catmeta:"id=systembackups;title=Backups;icon=backup;url=/system/backups;description=Create encrypted recovery backups of Arcane data and configuration"`
		ProjectBackupDiscoveryPending    SettingVariable `key:"projectBackupDiscoveryPending,internal" default:"false"`

		FederatedCredentialsCategoryPlaceholder SettingVariable `key:"federatedCredentialsCategory,internal" default:"" meta:"label=Federated Credentials;type=internal;keywords=federated,credentials,workload,identity,oidc,token exchange,ci,github,gitlab;category=authentication;description=Manage workload identity federation credentials"`
		WebhooksCategoryPlaceholder             SettingVariable `key:"webhooksCategory,internal" default:"" meta:"label=Webhooks;type=internal;keywords=webhooks,trigger,inbound,http,container,stack,gitops,updater,automation,ci,cd;category=webhooks;description=Manage inbound webhooks to trigger updates" catmeta:"id=webhooks;title=Webhooks;icon=globe;url=/system/webhooks;description=Create and manage inbound webhooks to trigger container, stack, or GitOps updates"`
		DockerAPITimeout                        SettingVariable `key:"dockerApiTimeout" default:"30" meta:"label=Docker API Timeout;type=integer;min=0;keywords=docker,api,timeout,seconds,list,operations;category=timeouts;description=Timeout for shared Docker list and system calls outside the container, image, volume, network, project and swarm settings in seconds" catmeta:"id=timeouts;title=Timeouts;icon=clock;url=/settings/timeouts;description=Configure operation timeouts for slow networks or hardware"`
		DockerImagePullTimeout                  SettingVariable `key:"dockerImagePullTimeout" default:"600" meta:"label=Docker Image Pull Timeout;type=integer;min=0;keywords=docker,image,pull,timeout,seconds,download;category=timeouts;description=Timeout for Docker image pulls in seconds"`
		TrivyScanTimeout                        SettingVariable `key:"trivyScanTimeout" default:"900" meta:"label=Trivy Scan Timeout;type=integer;min=0;keywords=trivy,vulnerability,scan,timeout,seconds,cve;category=timeouts;description=Timeout for Trivy image scans in seconds"`
		GitOperationTimeout                     SettingVariable `key:"gitOperationTimeout" default:"300" meta:"label=Git Operation Timeout;type=integer;min=0;keywords=git,clone,timeout,seconds,repository;category=timeouts;description=Timeout for Git clone/fetch operations in seconds"`
		HTTPClientTimeout                       SettingVariable `key:"httpClientTimeout" default:"30" meta:"label=HTTP Client Timeout;type=integer;min=0;keywords=http,client,timeout,seconds,api,request;category=timeouts;description=Default timeout for HTTP requests in seconds"`
		RegistryTimeout                         SettingVariable `key:"registryTimeout" default:"30" meta:"label=Registry Timeout;type=integer;min=0;keywords=registry,timeout,seconds,docker,auth;category=timeouts;description=Timeout for container registry operations in seconds"`
		RegistryTagTimeout                      SettingVariable `key:"registryTagTimeout" default:"120" meta:"label=Registry Tag Timeout;type=integer;min=0;keywords=registry,tags,timeout,seconds,pagination,update,version;category=timeouts;description=Timeout for listing every tag in a repository during version update checks in seconds"`
		ProxyRequestTimeout                     SettingVariable `key:"proxyRequestTimeout" default:"60" meta:"label=Proxy Request Timeout;type=integer;min=0;keywords=proxy,request,timeout,seconds,forward;category=timeouts;description=Timeout for proxied requests in seconds"`
		DeployWaitTimeout                       SettingVariable `key:"deployWaitTimeout" default:"600" meta:"label=Deploy Wait Timeout;type=integer;min=0;keywords=deploy,compose,up,wait,healthy,depends_on,timeout,seconds;category=timeouts;description=Timeout waiting for services to become healthy or complete during a deploy in seconds"`
		JobRunTimeout                           SettingVariable `key:"jobRunTimeout" default:"1800" meta:"label=Job Run Timeout;type=integer;min=0;keywords=job,run,compose,manual,oneoff,timeout,seconds;category=timeouts;description=Timeout for a manual Compose job run in seconds"`
		ContainerOperationTimeout               SettingVariable `key:"containerOperationTimeout" default:"30" meta:"label=Container Operation Timeout;type=integer;min=0;keywords=container,create,start,stop,remove,inspect,timeout,seconds;category=timeouts;description=Timeout for each Docker API call made by container operations in seconds"`
		ImageOperationTimeout                   SettingVariable `key:"imageOperationTimeout" default:"30" meta:"label=Image Operation Timeout;type=integer;min=0;keywords=image,inspect,remove,tag,history,search,timeout,seconds;category=timeouts;description=Timeout for each Docker API call made by image operations in seconds"`
		VolumeOperationTimeout                  SettingVariable `key:"volumeOperationTimeout" default:"30" meta:"label=Volume Operation Timeout;type=integer;min=0;keywords=volume,create,remove,inspect,browse,timeout,seconds;category=timeouts;description=Timeout for each Docker API call made by volume operations in seconds"`
		NetworkOperationTimeout                 SettingVariable `key:"networkOperationTimeout" default:"30" meta:"label=Network Operation Timeout;type=integer;min=0;keywords=network,create,remove,connect,disconnect,prune,timeout,seconds;category=timeouts;description=Timeout for each Docker API call made by network operations in seconds"`
		ProjectOperationTimeout                 SettingVariable `key:"projectOperationTimeout" default:"30" meta:"label=Project Operation Timeout;type=integer;min=0;keywords=project,compose,stack,load,lifecycle,timeout,seconds;category=timeouts;description=Timeout for loading a Compose project and for each Docker API call made by project operations in seconds"`
		ProjectTransferTimeout                  SettingVariable `key:"projectTransferTimeout" default:"1800" meta:"label=Project Transfer Timeout;type=integer;min=0;keywords=project,transfer,migrate,move,environment,timeout,seconds;category=timeouts;description=Timeout for each step of a project transfer between agents in seconds"`
		SwarmOperationTimeout                   SettingVariable `key:"swarmOperationTimeout" default:"30" meta:"label=Swarm Operation Timeout;type=integer;min=0;keywords=swarm,service,stack,node,config,secret,timeout,seconds;category=timeouts;description=Timeout for each Docker API call made by swarm operations other than stack deploys in seconds"`
		GitSyncTimeout                          SettingVariable `key:"gitSyncTimeout" default:"300" meta:"label=GitOps Sync Timeout;type=integer;min=0;keywords=gitops,git,sync,deploy,browse,backup,timeout,seconds;category=timeouts;description=Timeout for the Git source phase of a GitOps sync and for file browse or backup lookups in seconds"`

		HTTP2ReceiveWindowMb      SettingVariable `key:"http2ReceiveWindowMb" default:"32" meta:"label=HTTP/2 Receive Window (MiB, Manager Only);type=integer;min=1;max=256;keywords=agent,tunnel,http2,grpc,receive,window,buffer,throughput,latency,memory,mib;category=tunnel;description=HTTP/2 receive buffer per stream in MiB. Only applies to the Arcane manager's server. Values set on agents have no effect. Larger values speed up agent transfers on high-latency links. Any HTTP/2 client can make the manager buffer up to 2x this value per connection. Requires restarting the manager" catmeta:"id=tunnel;title=Agent Tunnel;icon=remoteenvironment;url=/settings/tunnel;description=Tune agent tunnel buffer windows for throughput and memory use"`
		AgentTunnelStreamWindowMb SettingVariable `key:"agentTunnelStreamWindowMb" default:"16" meta:"label=Agent Tunnel Stream Window (MiB);type=integer;min=1;max=64;keywords=agent,tunnel,yamux,stream,window,buffer,throughput,latency,memory,mib;category=tunnel;description=Receive window per multiplexed stream on this agent's tunnel in MiB. The agent sends it to the manager when the tunnel connects and both sides use it. Larger values speed up transfers on high-latency links but each side may hold up to this much data in RAM for every active transfer. Applies on the next tunnel reconnect. Open tunnels keep their window"`
	}

	SettingKeyNotFoundError struct {
		field string
	}

	SettingSensitiveForbiddenError struct {
		field string
	}

	OidcConfig struct {
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
		IssuerURL    string `json:"issuerUrl"`
		Scopes       string `json:"scopes"`

		AuthorizationEndpoint       string `json:"authorizationEndpoint,omitempty"`
		TokenEndpoint               string `json:"tokenEndpoint,omitempty"`
		UserinfoEndpoint            string `json:"userinfoEndpoint,omitempty"`
		JwksURI                     string `json:"jwksUri,omitempty"`
		DeviceAuthorizationEndpoint string `json:"deviceAuthorizationEndpoint,omitempty"`

		GroupsClaim string `json:"groupsClaim,omitempty"`

		SkipTlsVerify bool `json:"skipTlsVerify"`
	}
)

const (
	SettingVisibilityPublic   SettingVisibility = 0
	SettingVisibilityNonAdmin SettingVisibility = 1
	SettingVisibilityAll      SettingVisibility = 2
	redactionMask                               = "XXXXXXXXXX"

	SettingScopeManager        SettingScope = "manager"
	SettingScopeAuthentication SettingScope = "authentication"
	SettingScopeEnvironment    SettingScope = "environment"
)

var settingsFieldCache struct {
	byKey   map[string]settingFieldMeta
	ordered []settingFieldMeta
	once    sync.Once
}

func (s SettingVariable) IsTrue() bool {
	ok, _ := strconv.ParseBool(s.Value)
	return ok
}

func (s SettingVariable) AsInt() int {
	val, _ := strconv.Atoi(s.Value)
	return val
}

func (s SettingVariable) AsDurationSeconds() time.Duration {
	val, err := strconv.Atoi(s.Value)
	return kit.Ternary(err != nil, 0, time.Duration(val)*time.Second)
}

func buildSettingsFieldCache() {
	rt := reflect.TypeFor[Settings]()
	ordered := make([]settingFieldMeta, 0, rt.NumField())
	byKey := make(map[string]settingFieldMeta, rt.NumField())

	for i := range rt.NumField() {
		field := rt.Field(i)
		key, attrs, _ := strings.Cut(field.Tag.Get("key"), ",")
		if key == "" {
			continue
		}

		attrList := strings.Split(attrs, ",")
		metaTag := normalization.ParseMetaTag(field.Tag.Get("meta"))
		minValue, minErr := strconv.ParseFloat(metaTag["min"], 64)
		maxValue, maxErr := strconv.ParseFloat(metaTag["max"], 64)

		meta := settingFieldMeta{
			index:               i,
			position:            len(ordered),
			key:                 key,
			envName:             EnvName(key, field.Tag.Get("env")),
			defaultValue:        field.Tag.Get("default"),
			valueType:           cmp.Or(metaTag["type"], "text"),
			min:                 kit.Ternary(minErr == nil, kit.Some(minValue), kit.None[float64]()),
			max:                 kit.Ternary(maxErr == nil, kit.Some(maxValue), kit.None[float64]()),
			values:              kit.TrimNonEmpty(strings.Split(metaTag["values"], "|")),
			isPublic:            slices.Contains(attrList, "public"),
			isVisibleToNonAdmin: slices.Contains(attrList, "public") || slices.Contains(attrList, "authrequired"),
			isSensitive:         slices.Contains(attrList, "sensitive"),
			isEncrypted:         slices.Contains(attrList, "sensitive") && !slices.Contains(attrList, "internal"),
			isInternal:          slices.Contains(attrList, "internal"),
			scope:               settingScope(slices.Contains(attrList, "manager"), metaTag["category"]),
		}
		ordered = append(ordered, meta)
		byKey[key] = meta
	}

	settingsFieldCache.ordered = ordered
	settingsFieldCache.byKey = byKey
}

func settingScope(managerOnly bool, category string) SettingScope {
	switch {
	case managerOnly && category == "authentication":
		return SettingScopeAuthentication
	case managerOnly:
		return SettingScopeManager
	default:
		return SettingScopeEnvironment
	}
}

func settingsFields() ([]settingFieldMeta, map[string]settingFieldMeta) {
	settingsFieldCache.once.Do(buildSettingsFieldCache)
	return settingsFieldCache.ordered, settingsFieldCache.byKey
}

func validateValue(meta settingFieldMeta, value string) error {
	invalid := func(format string, args ...any) error {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: meta.key, Err: fmt.Errorf(format, args...)})
	}
	number, numberErr := strconv.ParseFloat(value, 64)
	_, integerErr := strconv.Atoi(value)
	_, cronErr := schedule.Normalize(value, meta.key)
	if cronErr == nil {
		// The value is stored and parsed as typed, so it must also parse unnormalized ("@daily " does not).
		_, cronErr = cron.ParseStandard(value)
	}

	if meta.key == "projectsDirectories" {
		if _, err := projectsDirectoryContainerPaths(value); err != nil {
			return invalid("%w", err)
		}
		return nil
	}

	switch {
	case meta.key == "toolsImageVersion" && value != "latest" && !volumes.IsToolsVersion(value),
		meta.key == "rusticImageVersion" && value != "latest" && !volumes.IsRusticVersion(value):
		return invalid("%s must be latest or a release version", meta.key)
	case meta.valueType == "boolean" && value != "true" && value != "false":
		return invalid("%s must be true or false", meta.key)
	case meta.valueType == "cron" && value != "" && cronErr != nil:
		return invalid("%s must be a valid cron expression: %w", meta.key, cronErr)
	case len(meta.values) > 0 && !slices.Contains(meta.values, value):
		return invalid("%s must be one of %s", meta.key, strings.Join(meta.values, ", "))
	case meta.valueType != "integer" && meta.valueType != "number":
		return nil
	case meta.valueType == "integer" && integerErr != nil:
		return invalid("%s must be a whole number", meta.key)
	case numberErr != nil || math.IsNaN(number) || math.IsInf(number, 0):
		return invalid("%s must be a number", meta.key)
	case number < meta.min.OrElse(math.Inf(-1)):
		return invalid("%s must be at least %g", meta.key, meta.min.MustGet())
	case number > meta.max.OrElse(math.Inf(1)):
		return invalid("%s must be at most %g", meta.key, meta.max.MustGet())
	default:
		return nil
	}
}

func (s *Settings) RusticImage() volumes.ToolsImage {
	return volumes.ToolsImage{ //exhaustruct:enforce
		Repository: volumes.RusticRepoPath,
		Registry:   s.RusticImageRegistry.Value,
		Version:    s.RusticImageVersion.Value,
		AlwaysPull: s.RusticImageAlwaysPull.IsTrue(),
	}
}

func (s *Settings) ToolsImage() volumes.ToolsImage {
	return volumes.ToolsImage{ //exhaustruct:enforce
		Repository: "",
		Registry:   s.ToolsImageRegistry.Value,
		Version:    s.ToolsImageVersion.Value,
		AlwaysPull: s.ToolsImageAlwaysPull.IsTrue(),
	}
}

func (s *Settings) PasswordPolicy() validation.PasswordPolicy {
	return validation.PasswordPolicy{
		MinLength:        s.AuthPasswordMinLength.AsInt(),
		RequireUppercase: s.AuthPasswordRequireUppercase.Value != "false",
		RequireLowercase: s.AuthPasswordRequireLowercase.Value != "false",
		RequireNumber:    s.AuthPasswordRequireNumber.Value != "false",
		RequireSymbol:    s.AuthPasswordRequireSymbol.Value != "false",
	}
}

func (s *Settings) Clone() *Settings {
	if s == nil {
		return &Settings{}
	}

	return new(*s)
}

func fieldVisibleForSettingVisibility(field settingFieldMeta, visibility SettingVisibility) bool {
	switch visibility {
	case SettingVisibilityPublic:
		return field.isPublic
	case SettingVisibilityNonAdmin:
		return field.isVisibleToNonAdmin
	case SettingVisibilityAll:
		return true
	default:
		return false
	}
}

func (s *Settings) FieldByKey(key string) (defaultValue string, isPublic, isSensitive bool, err error) {
	rv := reflect.ValueOf(s).Elem()
	_, byKey := settingsFields()

	field, ok := byKey[key]
	if !ok {
		return "", false, false, SettingKeyNotFoundError{field: key}
	}

	valueField := rv.Field(field.index).FieldByName("Value")
	return valueField.String(), field.isPublic, field.isSensitive, nil
}

func (s *Settings) UpdateField(key, value string, noSensitive bool) error {
	rv := reflect.ValueOf(s).Elem()
	_, byKey := settingsFields()

	field, ok := byKey[key]
	if !ok {
		return SettingKeyNotFoundError{field: key}
	}

	if noSensitive && field.isSensitive {
		return SettingSensitiveForbiddenError{field: key}
	}
	if err := validateValue(field, value); err != nil {
		return err
	}

	valueField := rv.Field(field.index).FieldByName("Value")
	if !valueField.CanSet() {
		return fmt.Errorf("field Value in SettingVariable is not settable for config key '%s'", key)
	}

	valueField.SetString(value)
	return nil
}

func (e SettingKeyNotFoundError) Error() string {
	return "cannot find setting key '" + e.field + "'"
}

func (e SettingKeyNotFoundError) Is(target error) bool {
	x := SettingKeyNotFoundError{}
	return errors.As(target, &x)
}

func (e SettingSensitiveForbiddenError) Error() string {
	return "field '" + e.field + "' is sensitive and can't be updated"
}

func (e SettingSensitiveForbiddenError) Is(target error) bool {
	x := SettingSensitiveForbiddenError{}
	return errors.As(target, &x)
}
