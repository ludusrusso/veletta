allow_k8s_contexts('kind-veletta')
profile = read_yaml('veletta.yaml')
selected = read_yaml('satl-repositories.yaml', default={}).get('repositories', {})

def checkout(name):
    return selected.get(name, profile['repositories'][name]['path'])

project = profile['id']
src = checkout('fy-server')
local('mkdir -p .build/server', quiet=True)
local_resource('fy-server-compile',
               cmd=['scripts/fy-server-build.sh', src, '.build/server'],
               deps=[src + '/' + d for d in ['main.go', 'cmd', 'pkg', 'internal', 'db', 'x', 'go.mod', 'go.sum']])
docker_build(project + '-fy-server', '.build/server', dockerfile='fy-server.Dockerfile', only=['fy-server'])
docker_build(project + '-www', checkout('www'),
             build_args={'NEXT_PUBLIC_SITE_ORIGIN': 'https://' + project + '.localhost',
                         'NEXT_PUBLIC_DEV_LOGIN_USERS': str(read_file('dev-login-users.json'))},
             ignore=['node_modules', '.next', '.git', '.env*', 'AGENTS.md', 'CLAUDE.md', 'docs', '.claude',
                     'test-results', 'storybook-static'])
k8s_yaml('stack.yaml')
k8s_resource('fy-server', resource_deps=['fy-server-compile', 'postgres', 'nats', 'mocks'])
