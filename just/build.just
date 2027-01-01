set working-directory := '..'

[default]
[private]
list:
    @{{ just_executable() }} --justfile {{ justfile() }} --list build

# Application code: frontend, backend, windows, all
mod single 'build/single.just'

# Container images: manager, agent, agent-windows [tag] [--push]
mod image 'build/image.just'
