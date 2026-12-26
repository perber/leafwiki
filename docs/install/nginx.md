# LeafWiki Demo Setup (with nginx and HTTPS)

This guide demonstrates how to install **LeafWiki** on Ubuntu, configure **nginx** as a reverse proxy, and secure it with a free **Let's Encrypt** SSL certificate via **Certbot**.

---

## 1. Install LeafWiki

Run the installation script:

```bash
curl -sL https://raw.githubusercontent.com/perber/leafwiki/main/install.sh -o install.sh
chmod +x ./install.sh
sudo ./install.sh --arch amd64 --port 8080 --host 127.0.0.1
# Use --arch arm64 on ARM hosts (e.g. some cloud instances / Raspberry Pi).
```

Thanks to @Hugo-Galley for providing this installation script!

During installation, you’ll be prompted for:

- **JWT secret:** choose a secure secret  
- **Admin password:** for the LeafWiki admin user  
- **Public read access (y/N):** enter `y` if you want guests to read without login  
- **Data directory (default: `$PWD/data`):** press Enter for default or specify a path  

When complete, LeafWiki will be running as a systemd service:

```
Host: 127.0.0.1
Port: 8080
DataDirectory: /path/to/data
Status: active
```

---

## 2. Install nginx

```bash
sudo apt update
sudo apt install nginx -y
```

Enable and start nginx:

```bash
sudo systemctl enable nginx
sudo systemctl start nginx
```

---

## 3. Configure nginx as Reverse Proxy

Create a new site configuration file:

```bash
sudo nano /etc/nginx/sites-available/wiki.example.com.conf
```

Add the following content:

```nginx
server {
    listen 80;
    listen [::]:80;

    server_name wiki.example.com;

    location / {
        proxy_pass         http://127.0.0.1:8080;
        proxy_http_version 1.1;

        proxy_set_header   Host              $host;
        proxy_set_header   X-Real-IP         $remote_addr;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;
    }
}
```

Enable the site and reload nginx:

```bash
sudo ln -s /etc/nginx/sites-available/wiki.example.com.conf /etc/nginx/sites-enabled/wiki.example.com.conf
sudo nginx -t
sudo systemctl reload nginx
```

Tell LeafWiki that nginx is its proxy, so it reads the visitor's address from `X-Forwarded-For`. Without it every visitor shares nginx's address `127.0.0.1` in the access log, rate limits and login backoff. Add this line to `/etc/leafwiki/.env` and restart LeafWiki:

```bash
LEAFWIKI_TRUSTED_PROXY_IPS=127.0.0.1
```

```bash
sudo systemctl restart leafwiki
```

Now LeafWiki should be accessible at  
➡️ `http://wiki.example.com`

---

## 4. Install Certbot and Obtain an SSL Certificate

Install Certbot with nginx support:

```bash
sudo apt update
sudo apt install certbot python3-certbot-nginx -y
```

Obtain and install the certificate:

```bash
sudo certbot --nginx -d wiki.example.com
```

Follow the prompts:

- Enter a valid **email address**
- Agree to the **Terms of Service**
- (Optional) share your email with EFF
- Certbot will automatically edit the nginx config and enable HTTPS

---

## 5. Final nginx Configuration (with HTTPS)

After Certbot runs, your configuration at  
`/etc/nginx/sites-available/wiki.example.com.conf`  
should look like this:

```nginx
server {
    server_name wiki.example.com;
    client_max_body_size 50M;

    location / {
        proxy_pass         http://127.0.0.1:8080;
        proxy_http_version 1.1;

        proxy_set_header   Host              $host;
        proxy_set_header   X-Real-IP         $remote_addr;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;
    }

    listen [::]:443 ssl ipv6only=on; # managed by Certbot
    listen 443 ssl;                  # managed by Certbot
    ssl_certificate     /etc/letsencrypt/live/wiki.example.com/fullchain.pem;  # managed by Certbot
    ssl_certificate_key /etc/letsencrypt/live/wiki.example.com/privkey.pem;    # managed by Certbot
    include             /etc/letsencrypt/options-ssl-nginx.conf;                # managed by Certbot
    ssl_dhparam         /etc/letsencrypt/ssl-dhparams.pem;                      # managed by Certbot
}

server {
    if ($host = wiki.example.com) {
        return 301 https://$host$request_uri;
    } # managed by Certbot

    listen 80;
    listen [::]:80;

    server_name wiki.example.com;
    return 404; # managed by Certbot
}
```

Now LeafWiki is available securely at:  
➡️ **https://wiki.example.com**

---

## 6. Serve LeafWiki under a URL prefix

To serve the wiki at `https://wiki.example.com/wiki/`, configure both LeafWiki and nginx to use the same prefix.

Set `LEAFWIKI_BASE_PATH=/wiki` in LeafWiki's environment (for the installation above, edit `/etc/leafwiki/.env`) and restart LeafWiki:

```bash
sudo systemctl restart leafwiki
```

For Docker, set the same environment variable or pass `--base-path=/wiki` to the container. The base path has a leading slash and no trailing slash.

In the HTTPS `server` block from step 5, replace `location /` with these two locations, keeping the TLS settings and `client_max_body_size`:

```nginx
location = /wiki {
    return 301 /wiki/;
}

location /wiki/ {
    proxy_pass         http://127.0.0.1:8080;
    proxy_http_version 1.1;

    proxy_set_header   Host              $host;
    proxy_set_header   X-Real-IP         $remote_addr;
    proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
    proxy_set_header   X-Forwarded-Proto $scheme;
}
```

Keep `proxy_pass` without a trailing slash or URI part. For example, `proxy_pass http://127.0.0.1:8080/;` would strip `/wiki/` from the forwarded request. LeafWiki expects that prefix when `--base-path=/wiki` is configured, so requests for assets such as `/wiki/static/...` would return 404.

Do not force `proxy_set_header Accept-Encoding gzip;`. Leave the browser's header unchanged; if desired, configure compression with nginx's `gzip` directives instead.

Validate and reload the configuration:

```bash
sudo nginx -t
sudo systemctl reload nginx
```

Open `https://wiki.example.com/wiki/` and confirm that the page and its CSS/JavaScript assets load. Requests to `/wiki` should redirect to `/wiki/`.

---

## 7. Share links behind a proxy that requires a login

Skip this section unless [share links](../share-links.md) are on (experimental: switched on under Settings → Public links, or pinned with `--enable-share-links`) and the proxy in front of LeafWiki asks every visitor to log in, for example nginx with `auth_request` or oauth2-proxy. A share link is opened by people without an account, so the proxy has to let these requests through without a login:

| Path | What it is |
|---|---|
| `/s/…` | the share link viewer (the token is in the URL) |
| `/api/shared/…` | the pages, navigation and files the viewer reads through the link |
| `/static/…` | the app's JavaScript and CSS |
| `/api/config`, `/api/branding` | settings and branding the app loads at start |
| `/branding/…`, `/favicon.svg`, `/favicon.ico`, `/custom.css` | logo, icons and the custom stylesheet |
| `/api/auth/me` (GET), `/api/auth/refresh-token` (POST) | the calls the app makes at start to learn who is logged in |

With `LEAFWIKI_BASE_PATH`, put the base path in front of every path (`/wiki/s/…`).

Two rules keep this safe:

- **Never forward an identity on these paths that the client sent.** If LeafWiki reads the user from a header (`--enable-http-remote-user`), clear that header on every location below, otherwise a visitor could send `Remote-User: admin` past the login. Clear every identity header you configured, also the one from `--http-remote-user-email-header-name`.
- **Keep LeafWiki's own access control on.** These paths answer anonymously only what LeafWiki allows anonymous visitors. Do not rely on the proxy alone with `--disable-auth`.

LeafWiki answers below `/s/` and `/api/shared/` with `Referrer-Policy: no-referrer`, `X-Robots-Tag: noindex, nofollow` and `Cache-Control: no-store` and logs only `/s/…` and the route template instead of the token. Don't let the proxy cache these responses or write the full URL into its own logs. nginx's default `access_log` does, so turn it off for those locations as below, or use a log format without `$request`; nginx's `error_log` still names the request (`request: "GET /s/<token> …"`) when LeafWiki can't be reached, so keep that file as private as the links. oauth2-proxy logs every request with its URL unless you pass `--request-logging=false`.

### nginx with `auth_request` (oauth2-proxy as the auth service)

This extends the HTTPS `server` block from step 5. It assumes oauth2-proxy listens on `127.0.0.1:4180` with `--set-xauthrequest` and LeafWiki runs with `--enable-http-remote-user` and `--trusted-proxy-ips=127.0.0.1`. Put the shared proxy settings into a snippet, because a location that sets one `proxy_set_header` inherits none from the server block:

```nginx
# /etc/nginx/snippets/leafwiki-proxy.conf
proxy_pass         http://127.0.0.1:8080;
proxy_http_version 1.1;
proxy_set_header   Host              $host;
proxy_set_header   X-Real-IP         $remote_addr;
proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
proxy_set_header   X-Forwarded-Proto $scheme;
```

```nginx
location /oauth2/ {
    proxy_pass       http://127.0.0.1:4180;
    proxy_set_header Host                    $host;
    proxy_set_header X-Real-IP               $remote_addr;
    proxy_set_header X-Auth-Request-Redirect $request_uri;
}

location = /oauth2/auth {
    internal;
    proxy_pass              http://127.0.0.1:4180;
    proxy_set_header        Host            $host;
    proxy_set_header        X-Real-IP       $remote_addr;
    proxy_set_header        X-Forwarded-Uri $request_uri;
    proxy_set_header        Content-Length  "";
    proxy_pass_request_body off;
}

# Share links and what the app needs to start: no login, no identity.
location ~ ^/(s|api/shared|static|branding)(/|$) {
    # nginx matches the decoded, cleaned path but forwards the path as sent;
    # refuse a request whose original path doesn't start the same way.
    if ($request_uri !~ "^/(s|api/shared|static|branding)(/|\?|$)") {
        return 404;
    }
    access_log off;
    include          snippets/leafwiki-proxy.conf;
    proxy_set_header Remote-User "";
}

location ~ ^/(api/config|api/branding|favicon\.svg|favicon\.ico|custom\.css)$ {
    if ($request_uri !~ "^/(api/config|api/branding|favicon\.svg|favicon\.ico|custom\.css)(\?|$)") {
        return 404;
    }
    include          snippets/leafwiki-proxy.conf;
    proxy_set_header Remote-User "";
}

# Who is logged in: with a login the identity is forwarded, without one
# LeafWiki answers "not logged in" instead of the proxy redirecting.
location ~ ^/api/auth/(me|refresh-token)$ {
    if ($request_uri !~ "^/api/auth/(me|refresh-token)(\?|$)") {
        return 404;
    }
    auth_request     /oauth2/auth;
    auth_request_set $leafwiki_user $upstream_http_x_auth_request_user;
    error_page       401 = @leafwiki_anonymous;
    include          snippets/leafwiki-proxy.conf;
    proxy_set_header Remote-User $leafwiki_user;
}

location @leafwiki_anonymous {
    include          snippets/leafwiki-proxy.conf;
    proxy_set_header Remote-User "";
}

# Everything else needs a login.
location / {
    auth_request     /oauth2/auth;
    auth_request_set $leafwiki_user $upstream_http_x_auth_request_user;
    error_page       401 =403 /oauth2/sign_in;
    include          snippets/leafwiki-proxy.conf;
    proxy_set_header Remote-User $leafwiki_user;
}
```

If LeafWiki uses its own login form behind the proxy instead of `--enable-http-remote-user`, drop the `Remote-User` lines, the `auth_request_set` lines and the `@leafwiki_anonymous` location, and let `/api/auth/me` and `/api/auth/refresh-token` through like `/api/config`.

### oauth2-proxy as the reverse proxy

When oauth2-proxy itself forwards to LeafWiki (`--upstream=http://127.0.0.1:8080`), list the paths as routes that skip the login. Anchor every pattern with `^`, so a path that only contains `/s/` further down still needs a login:

```bash
oauth2-proxy \
  --upstream=http://127.0.0.1:8080 \
  --skip-auth-route='GET=^/s(/|$)' \
  --skip-auth-route='GET=^/api/shared/' \
  --skip-auth-route='GET=^/static/' \
  --skip-auth-route='GET=^/branding/' \
  --skip-auth-route='GET=^/(api/config|api/branding|favicon\.svg|favicon\.ico|custom\.css)$' \
  --skip-auth-strip-headers=true \
  --pass-user-headers=true \
  --request-logging=false
  # plus your provider and cookie settings
```

With `--enable-http-remote-user`, run LeafWiki with `--http-remote-user-header-name=X-Forwarded-User` (and `--http-remote-user-email-header-name=X-Forwarded-Email` if you use it), the headers `--pass-user-headers=true` sets. oauth2-proxy never sets or removes LeafWiki's default `Remote-User`, so with that default a client-sent `Remote-User` would reach LeafWiki on every route. `--skip-auth-strip-headers=true` removes only the headers oauth2-proxy itself injects (`X-Forwarded-User`, `X-Forwarded-Email`, …) when a client sends them on a skipped route. `--request-logging=false` keeps the token URLs out of oauth2-proxy's request log; alternatively use a `--request-logging-format` without `{{.RequestURI}}`. oauth2-proxy forwards no identity on a skipped route, so with `--enable-http-remote-user` leave `/api/auth/me` behind the login: for a visitor without a login that call fails, and the app carries on as not logged in. With LeafWiki's own login form, also skip `--skip-auth-route='^/api/auth/(me|refresh-token)$'`.

With `LEAFWIKI_BASE_PATH=/wiki`, write `^/wiki/s(/|$)` and so on.

---

## 8. Auto-Renew SSL Certificates

Certbot installs a renewal timer automatically.  
You can test it with:

```bash
sudo certbot renew --dry-run
```

---

✅ **Result:**  
- LeafWiki runs locally on port `8080`  
- nginx proxies requests from your domain  
- HTTPS is automatically managed by Let’s Encrypt  