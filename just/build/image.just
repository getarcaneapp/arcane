set working-directory := '../..'

[default]
[private]
list:
    @{{ just_executable() }} --justfile {{ justfile() }} --list build::image

[arg('push', long, value='--push')]
manager tag='arcane:latest' push='':
    docker buildx build {{ push }} --platform linux/arm64,linux/amd64,linux/arm/v7 -f 'docker/Dockerfile' --build-arg ENABLED_FEATURES="{{ env('ENABLED_FEATURES', env('BUILD_FEATURES', '')) }}" -t "{{ tag }}" .

[arg('push', long, value='--push')]
agent tag='arcane-agent:latest' push='':
    docker buildx build {{ push }} --platform linux/arm64,linux/amd64,linux/arm/v7 -f 'docker/Dockerfile-agent' --build-arg ENABLED_FEATURES="{{ env('ENABLED_FEATURES', env('BUILD_FEATURES', '')) }}" -t "{{ tag }}" .

# Windows Server 2022 and 2025. Needs a buildx builder that uses the docker-container driver.
[arg('push', long, value='--push')]
agent-windows tag='arcane-agent:windows' push='':
    docker buildx build {{ push }} --platform 'windows(10.0.26100)/amd64,windows(10.0.20348)/amd64' -f 'docker/Dockerfile-agent-windows' -t "{{ tag }}" .
