external_url 'https://host.docker.internal:8443'

nginx['listen_port'] = 443
nginx['listen_https'] = true
nginx['ssl_certificate'] = '/etc/gitlab/ssl/host.docker.internal.crt'
nginx['ssl_certificate_key'] = '/etc/gitlab/ssl/host.docker.internal.key'

gitlab_rails['initial_root_password'] = File.read('/run/secrets/gitlab_root_password').strip
gitlab_rails['gitlab_shell_ssh_port'] = 2224
gitlab_rails['usage_ping_enabled'] = false
gitlab_rails['gitlab_default_projects_features_container_registry'] = false

# Official memory-constrained single-node recommendations, reduced further for
# one repository and one user.
puma['worker_processes'] = 0
sidekiq['concurrency'] = 5
alertmanager['enable'] = false
gitlab_exporter['enable'] = false
gitlab_kas['enable'] = false
node_exporter['enable'] = false
postgres_exporter['enable'] = false
prometheus_monitoring['enable'] = false
prometheus['enable'] = false
puma['exporter_enabled'] = false
redis_exporter['enable'] = false
sidekiq['metrics_enabled'] = false
registry['enable'] = false

letsencrypt['enable'] = false
