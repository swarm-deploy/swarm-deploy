# Authentication

swarm-deploy can protect the web UI and REST API with built-in HTTP Basic authentication or delegate authentication to a trusted reverse proxy.

Authentication is configured under `web.security.authentication`.

When `web.basePath` is configured, authentication covers the UI and API below that prefix and the authentication session cookie is scoped to the same path.

## HTTP Basic authentication

Basic authentication is useful for small or internal installations where a separate identity-aware proxy is not needed.

```yaml
web:
  security:
    authentication:
      basic:
        htpasswdFile: /run/secrets/swarm-deploy.htpasswd
```

`htpasswdFile` must contain bcrypt password hashes. Mounting the file as a Docker Secret is recommended.

For example, create a bcrypt entry with:

```bash
htpasswd -nB admin
```

Requests to the UI and API must then use HTTP Basic credentials from that file.

## Trusted reverse-proxy authentication

Configure your reverse proxy or SSO gateway to authenticate each request, discard any client-supplied login header and set it to the authenticated user's login. swarm-deploy uses this login for the request and its audit events.

```yaml
web:
  security:
    authentication:
      authProxy:
        loginHeader: X-Forwarded-User
        trustedProxies:
          - 192.0.2.10
          - 2001:db8:1::/64
```

Set `trustedProxies` to the IPv4 or IPv6 addresses or CIDR ranges of the proxies that connect directly to swarm-deploy. With multiple proxies, list the last hop. swarm-deploy checks the connection's remote address before reading the login header and ignores forwarding headers such as `X-Forwarded-For` for this check.

- With a non-empty list, an unlisted or unreadable peer address returns `401 Unauthorized`, even with a valid login header.
- Omitting `trustedProxies` or setting it to `[]` accepts the login header from any peer. Keep the web server inaccessible to untrusted clients.
- Invalid entries or a non-empty list without `loginHeader` prevent startup.

In Docker Swarm, trusting an entire overlay subnet allows every service on that subnet to supply a login. Use a dedicated overlay network for the proxy and swarm-deploy if you trust a subnet.

## No authentication

If neither `basic.htpasswdFile` nor `authProxy.loginHeader` is configured, the UI and API are served without authentication.

For exposed or shared environments, configure one authentication method or place swarm-deploy behind another trusted access-control layer.

The [task details endpoint](services.md#inspect-live-tasks) (`GET /api/v1/swarm/tasks/{taskID}`) exposes the task environment and computed template values. The original variable determines whether the UI hides both forms by default. When `encoded` is true, callers can recover both forms by decoding standard Base64. Template results, including service labels, are not checked separately.

Installations that serve the Web API without authentication must restrict access at the network or proxy layer.
