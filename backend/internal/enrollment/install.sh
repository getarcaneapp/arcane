#!/usr/bin/env bash
set -euo pipefail

releases=https://github.com/getarcaneapp/arcane/releases
image=ghcr.io/getarcaneapp/agent
binary=/usr/local/bin/arcane-agent
unit=/etc/systemd/system/arcane-agent.service
home=/var/lib/arcane-agent

red=$'\033[0;31m'
green=$'\033[0;32m'
yellow=$'\033[1;33m'
purple=$'\033[0;35m'
cyan=$'\033[0;36m'
bold=$'\033[1m'
reset=$'\033[0m'

version=${ARCANE_VERSION:-latest}
verbose=${VERBOSE:-false}
title='Installation Complete!'
current=''
download=''
method=''
docker_socket=/var/run/docker.sock
data=arcane-data
lxc=''
replace=''
reply=''
declare -A settings

usage() {
	cat <<-EOF
		Install the Arcane agent. The script asks how to run it and which settings to use.

		  install.sh [--token <enrollment-token>] [--manager-url <url>] [--mtls] [--method <method>]
		  install.sh --upgrade
		  install.sh --uninstall

		--method systemd, compose or run installs without asking questions.
		--upgrade and --uninstall are for the standalone agent.
		--verbose, -v shows detailed output.
		--help, -h shows this message.

		Set ARCANE_VERSION to install a specific release instead of the latest:

		  curl -fsSL <url> | sudo ARCANE_VERSION=v3.5.1 bash -s -- --token <enrollment-token>
	EOF
}

banner() {
	echo "$purple"
	cat <<-'EOF'
		    _
		   / \   _ __ ___ __ _ _ __   ___
		  / _ \ | '__/ __/ _` | '_ \ / _ \
		 / ___ \| | | (_| (_| | | | |  __/
		/_/   \_\_|  \___\__,_|_| |_|\___|

		Modern Docker Management, Designed for Everyone.
	EOF
	echo "$reset"
}

step() {
	current=$1
	if [[ $verbose == true ]]; then
		echo "$cyan$bold==> $1$reset"
	else
		echo -n "$cyan●$reset $1... "
	fi
}

finish() {
	[[ -z $current || $verbose == true ]] || echo "$1$reset"
	current=''
}

quiet() {
	local output
	if [[ $verbose == true ]]; then
		"$@" || fail "$1 failed with status $?"
	else
		output=$("$@" 2>&1) || fail "${output:-$1 failed with status $?}"
	fi
}

fail() {
	finish "${red}failed"
	echo "${red}[ERROR]$reset $*" >&2
	exit 1
}

current() {
	[[ ! -f $home/.env ]] || sed -nE "s/^[[:blank:]]*$1[[:blank:]]*=[[:blank:]]*//p" "$home/.env" | tail -n 1
}

prompt() {
	local question=$1 pattern=$2 default=$3 secret=${4:-} hint
	hint=${default:+ [${secret:-$default}]}
	while true; do
		read -r ${secret:+-s} -p "$question$hint: " reply </dev/tty || fail 'cancelled'
		[[ -z $secret ]] || echo
		if [[ -z $reply && -n $default ]]; then
			reply=$default
			return
		fi
		[[ $reply =~ ^($pattern)$ && $reply != *[\"\'\`\$\\#]* ]] && return
		echo 'That value is not valid.'
	done
}

ask() {
	local default
	default=$(current "$1")
	[[ $default =~ ^($3)$ ]] || default=$4
	prompt "$2" "$3" "$default" "${5:-}"
	settings[$1]=$reply
}

mounted() {
	local source
	source=$(docker container inspect -f "{{range .Mounts}}{{if eq .Destination \"$1\"}}{{or .Name .Source}}{{end}}{{end}}" arcane-agent) || return
	echo "${source:-$2}"
}

ask_method() {
	cat <<-EOF
		${bold}How should the Arcane agent run?$reset
		  1) Standalone, as a systemd service
		  2) Docker Compose
		  3) Docker run
	EOF
	prompt 'Choose 1, 2 or 3' '[123]' 1
	case "$reply" in
		1) method=systemd ;;
		2) method=compose ;;
		3) method=run ;;
	esac
}

ask_telemetry() {
	local signal default=n headers=''
	[[ -z $(current OTEL_EXPORTER_OTLP_ENDPOINT) ]] || default=y
	prompt 'Send telemetry to an OpenTelemetry collector? (y/n)' 'y|n' "$default"
	if [[ $reply == y ]]; then
		ask OTEL_EXPORTER_OTLP_ENDPOINT '  Collector URL' 'https?://[^[:space:]]+' ''
		ask OTEL_EXPORTER_OTLP_PROTOCOL '  Protocol (http/protobuf, grpc)' 'http/protobuf|grpc' http/protobuf
		if [[ ${settings[OTEL_EXPORTER_OTLP_ENDPOINT]} == "$(current OTEL_EXPORTER_OTLP_ENDPOINT)" ]]; then
			headers=$(current OTEL_EXPORTER_OTLP_HEADERS)
		fi
		prompt '  Headers, such as authorization=Bearer%20token (optional)' '.*' "$headers" 'keep current'
		settings[OTEL_EXPORTER_OTLP_HEADERS]=$reply
		for signal in METRICS TRACES LOGS; do
			ask "OTEL_${signal}_EXPORTER" "  Export ${signal,,} (otlp, none)" 'otlp|none' otlp
		done
	elif [[ $default == y ]]; then
		for signal in EXPORTER_OTLP_ENDPOINT EXPORTER_OTLP_PROTOCOL EXPORTER_OTLP_HEADERS METRICS_EXPORTER TRACES_EXPORTER LOGS_EXPORTER; do
			settings[OTEL_$signal]=''
		done
	fi
}

ask_settings() {
	[[ -n ${settings[ARCANE_AGENT_TOKEN]:-} ]] || ask ARCANE_AGENT_TOKEN 'Agent token from Arcane' 'arc_[A-Za-z0-9._-]+' '' 'keep current'
	if [[ -z ${settings[ARCANE_MANAGER_API_URL]:-} && ${settings[ARCANE_AGENT_TOKEN]} != arc_etkn_*.* ]]; then
		ask ARCANE_MANAGER_API_URL 'Manager URL' 'https?://[^[:space:]]+' ''
	fi
	if [[ $method != systemd ]]; then
		prompt 'Docker socket' '/[A-Za-z0-9._/-]+' "$docker_socket"
		docker_socket=$reply
	fi
	ask ARCANE_LOG_LEVEL 'Log level (debug, info, warn, error)' 'debug|info|warn|error' info
	ask ARCANE_LOG_JSON 'Write logs as JSON (true, false)' 'true|false' false
	ask_telemetry

	prompt 'Change advanced settings? (y/n)' 'y|n' n
	[[ $reply == y ]] || return 0
	ask ARCANE_AGENT_TRANSPORT '  Transport (auto, websocket, grpc)' 'auto|websocket|grpc' auto
	if [[ $method != systemd ]]; then
		prompt '  Is this host an LXC container? (y/n)' 'y|n' "$([[ -n $lxc ]] && echo y || echo n)"
		[[ $reply == y ]] && lxc=true || lxc=''
	fi
}

write_config() {
	local name names
	names=$(IFS='|' && echo "${!settings[*]}")
	umask 077
	touch "$home/.env"
	{
		for name in "${!settings[@]}"; do
			[[ -z ${settings[$name]} ]] || echo "$name=${settings[$name]}"
		done | sort
		sed -E "/^[[:blank:]]*($names)[[:blank:]]*=/d" "$home/.env"
	} >"$home/.env.new"
	mv "$home/.env.new" "$home/.env"
	umask 022
}

wait_for_agent() {
	local logs=$1
	shift
	for _ in {1..30}; do
		if "$@" &>/dev/null; then
			finish "${green}done"
			cat <<-EOF

				$green$bold════════════════════════════════════════════════════════════════
				                    $title
				════════════════════════════════════════════════════════════════$reset

				  ${bold}Settings:$reset $home
				  ${bold}Logs:$reset     $logs

				  ${cyan}Docs: https://getarcane.app/docs/remote/agents$reset

			EOF
			return
		fi
		sleep 2
	done
	fail "the agent did not start. See: $logs"
}

install_binary() {
	local arch
	case "$(uname -m)" in
		x86_64) arch=amd64 ;;
		aarch64 | arm64) arch=arm64 ;;
		armv7l | armv8l) arch=armv7 ;;
		i?86) arch=386 ;;
		riscv64) arch=riscv64 ;;
		*) fail "no agent is published for $(uname -m)" ;;
	esac

	local asset="arcane-agent_linux_$arch"
	if [[ $version == latest ]]; then
		version=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$releases/latest" 2>&1) || fail "$version"
		version=${version##*/}
	fi

	download=$(mktemp -d -p "$home")
	step "Downloading Arcane agent $version ($arch)"
	quiet curl -fsSL -o "$download/$asset" "$releases/download/$version/$asset"
	quiet curl -fsSL -o "$download/checksums.txt" "$releases/download/$version/arcane_${version#v}_checksums.txt"
	(cd "$download" && grep " $asset\$" checksums.txt | sha256sum -c --status) || fail "the checksum of $asset does not match"
	quiet install -m 0755 "$download/$asset" "$binary.new"
	quiet mv "$binary.new" "$binary"
	finish "${green}done"
}

start_service() {
	step 'Creating service'
	cat >"$unit" <<-EOF
		[Unit]
		Description=Arcane agent
		Documentation=https://getarcane.app/docs/remote/agents
		Wants=network-online.target
		After=network-online.target docker.service podman.socket

		[Service]
		User=root
		WorkingDirectory=$home
		PrivateTmp=true
		Environment=ARCANE_AGENT=true
		Environment=ARCANE_AGENT_MTLS_ASSETS_DIR=$home/data/agent-mtls-client
		Environment=ARCANE_PROJECTS_DIRECTORY=$home/data/projects
		Environment=ARCANE_TEMPLATES_DIRECTORY=$home/data/templates
		Environment=ARCANE_SWARM_STACK_SOURCES_DIRECTORY=$home/data/swarm/sources
		Environment=ARCANE_BUILDS_DIRECTORY=$home/data/builds
		EnvironmentFile=$home/.env
		ExecStart=$binary
		Restart=always
		RestartSec=10

		[Install]
		WantedBy=multi-user.target
	EOF
	quiet systemctl daemon-reload
	quiet systemctl enable arcane-agent
	finish "${green}done"
	step 'Starting Arcane agent'
	quiet systemctl restart arcane-agent
	cd "$home"
	wait_for_agent 'journalctl -u arcane-agent' env ARCANE_AGENT=true "$binary" health
}

yaml() {
	local value=${1//\$/\$\$}
	echo "'${value//\'/\'\'}'"
}

write_compose() {
	local file="$home/compose.yaml"
	printf '%s\n' \
		'services:' \
		'  arcane-agent:' \
		"    image: $image" \
		'    pull_policy: always' \
		'    container_name: arcane-agent' \
		'    restart: unless-stopped' \
		${lxc:+'    pid: host'} \
		'    env_file: .env' \
		'    volumes:' \
		"      - $(yaml "$docker_socket:/var/run/docker.sock")" \
		"      - $(yaml "$data:/app/data")" \
		${lxc:+'      - /proc:/proc'} >"$file.new"
	if [[ $data != /* ]]; then
		quiet docker volume create "$data"
		printf '%s\n' '' 'volumes:' "  '$data':" '    external: true' >>"$file.new"
	fi
	quiet docker compose -f "$file.new" config -q
	if [[ -f $file ]] && ! cmp -s "$file" "$file.new"; then
		mv "$file" "$file.old"
		echo "${yellow}[WARN]$reset Your previous Compose file is now $file.old"
	fi
	mv "$file.new" "$file"
}

start_container() {
	[[ $method == run ]] || write_compose
	step 'Starting Arcane agent'
	[[ -z $replace ]] || quiet docker rm -f arcane-agent
	if [[ $method == compose ]]; then
		quiet docker compose -f "$home/compose.yaml" up -d --pull never
	else
		quiet docker run -d --name arcane-agent --restart unless-stopped --env-file "$home/.env" \
			-v "$docker_socket:/var/run/docker.sock" -v "$data:/app/data" \
			${lxc:+--pid=host -v /proc:/proc} "$image"
	fi
	wait_for_agent 'docker logs arcane-agent' docker exec arcane-agent ./arcane-agent health
}

install_agent() {
	local interactive='' existing=''
	if [[ -z $method ]]; then
		{ : </dev/tty; } 2>/dev/null || fail 'there is no terminal to ask questions in. Add --method systemd, compose or run'
		interactive=true
		ask_method
	fi

	if [[ $method == systemd ]]; then
		[[ -d /run/systemd/system ]] || fail 'this host does not use systemd'
		! docker container inspect arcane-agent &>/dev/null || fail 'this host already has an arcane-agent container. Remove it first with: docker rm -f arcane-agent'
	else
		[[ ! -f $unit ]] || fail 'this host already runs the standalone agent. Remove it first with --uninstall'
		command -v docker >/dev/null || fail 'Docker is not installed. On a Podman host, use the standalone agent'
		[[ $method == run ]] || docker compose version &>/dev/null || fail 'Docker Compose is not installed'
		existing=$(docker container ls -aq -f 'name=^/arcane-agent$')
		if [[ -n $existing ]]; then
			docker_socket=$(mounted /var/run/docker.sock "$docker_socket")
			data=$(mounted /app/data "$data")
			lxc=$(mounted /proc '')
		fi
		[[ -n $interactive || -z $existing || ($method == compose && -f $home/compose.yaml) ]] || fail 'this host already has an arcane-agent container. Run the installer without --method to replace it and keep its data'
	fi

	if [[ -n $interactive ]]; then
		if [[ -n $existing ]]; then
			prompt 'Replace the existing arcane-agent container? Its data is kept, but not its other mounts and options. (y/n)' 'y|n' n
			[[ $reply == y ]] || fail 'the existing container was not changed'
			replace=true
		fi
		ask_settings
	fi
	[[ -n ${settings[ARCANE_AGENT_TOKEN]:-} ]] || fail '--method needs --token'
	if [[ ${settings[ARCANE_AGENT_TOKEN]} != "$(current ARCANE_AGENT_TOKEN)" ]]; then
		settings[ARCANE_MANAGER_API_URL]=${settings[ARCANE_MANAGER_API_URL]:-}
	fi
	[[ ${settings[ARCANE_AGENT_TOKEN]} == arc_etkn_*.* || -n ${settings[ARCANE_MANAGER_API_URL]-$(current ARCANE_MANAGER_API_URL)} ]] || fail 'this token does not include the manager URL. Add --manager-url'
	[[ $method == systemd || -S $docker_socket ]] || fail "there is no Docker socket at $docker_socket"

	install -d -m 0700 "$home"
	if [[ $method == systemd ]]; then
		install_binary
	else
		step "Pulling $image"
		quiet docker pull "$image"
		finish "${green}done"
	fi
	write_config
	if [[ $method == systemd ]]; then
		start_service
	else
		start_container
	fi
}

main() {
	local action=install
	while [[ $# -gt 0 ]]; do
		case "$1" in
			--token)
				settings[ARCANE_AGENT_TOKEN]=${2:?--token needs a value}
				[[ $2 =~ ^arc_[A-Za-z0-9._-]+$ ]] || fail '--token is not an Arcane agent token'
				shift
				;;
			--manager-url)
				settings[ARCANE_MANAGER_API_URL]=${2:?--manager-url needs a value}
				[[ $2 =~ ^https?://[^[:space:]\"\'\`\$\\#]+$ ]] || fail '--manager-url is not a valid URL'
				shift
				;;
			--method)
				method=${2:?--method needs a value}
				[[ $method =~ ^(systemd|compose|run)$ ]] || fail '--method must be systemd, compose or run'
				shift
				;;
			--verbose | -v) verbose=true ;;
			--help | -h)
				usage
				exit
				;;
			--mtls) settings[ARCANE_AGENT_MTLS_MODE]=required ;;
			--upgrade) action=upgrade ;;
			--uninstall) action=uninstall ;;
			*) usage && fail "unknown option $1" ;;
		esac
		shift
	done

	[[ $EUID -eq 0 ]] || fail 'run this script as root'
	[[ $action == install || -f $unit ]] || fail 'the standalone agent is not installed on this host'
	[[ $version == latest ]] || version=v${version#v}
	[[ $action == uninstall || $version =~ ^(latest|v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?)$ ]] || fail 'ARCANE_VERSION must be latest or a release such as v3.5.1'
	image=$image:$version
	trap 'finish "${red}failed"; rm -rf "$download"' EXIT

	case "$action" in
		install)
			banner
			install_agent
			;;
		upgrade)
			title='Update Complete!'
			install_binary
			start_service
			;;
		uninstall)
			step 'Removing Arcane agent'
			quiet systemctl disable --now arcane-agent
			rm -f "$unit" "$binary" "$binary.old"
			quiet systemctl daemon-reload
			finish "${green}done"
			echo "Arcane agent removed. Its settings and projects are still in $home"
			;;
	esac
}

main "$@"
