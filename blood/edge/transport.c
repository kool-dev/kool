// libevent owns nonblocking I/O, TLS and DNS. Blood selects the destination
// and constructs the upstream request. llhttp bounds forwarding to one message.
#include <arpa/inet.h>
#include <event2/buffer.h>
#include <event2/bufferevent.h>
#include <event2/bufferevent_ssl.h>
#include <event2/dns.h>
#include <event2/listener.h>
#include <event2/event.h>
#include <llhttp.h>
#include <openssl/ssl.h>
#include <signal.h>
#include <sys/stat.h>
#include <unistd.h>

extern int edge_route(const void *, size_t, const void *, size_t, int, void *, size_t);
enum { LIMIT = 65536 };
static struct event_base *loop;
static struct evdns_base *dns;
static SSL_CTX *ctx;
static llhttp_settings_t settings;
static int active;
static const struct timeval timeout = {300, 0};

typedef struct bufferevent Stream;
typedef struct {
    Stream *client, *server;
    llhttp_t parser;
    int complete, upgrade, connected, closing;
} Pair;

static void destroy(Pair *p) {
    if (p->server) bufferevent_free(p->server);
    bufferevent_free(p->client);
    free(p);
    active--;
}

static void finish(Pair *p, int code) {
    p->closing = 1;
    bufferevent_disable(p->client, EV_READ);
    if (p->server) bufferevent_disable(p->server, EV_READ | EV_WRITE);
    struct evbuffer *out = bufferevent_get_output(p->client);
    if (code) evbuffer_add_printf(out, "HTTP/1.1 %d Proxy Error\r\nConnection: close\r\nContent-Length: 0\r\n\r\n", code);
    bufferevent_setwatermark(p->client, EV_WRITE, 0, 0);
    if (!evbuffer_get_length(out)) destroy(p);
}

static void events(Stream *s, short flags, void *arg) {
    Pair *p = arg;
    if (flags & BEV_EVENT_CONNECTED) {
        if (s == p->server) p->connected = 1;
    } else if (s == p->client) destroy(p);
    else if (!p->closing) finish(p, p->connected ? 0 : 502);
}

static void drained(Stream *s, void *arg) {
    Pair *p = arg;
    if (p->closing) {
        if (s == p->client && !evbuffer_get_length(bufferevent_get_output(s))) destroy(p);
        return;
    }
    if (s == p->client && p->server) bufferevent_enable(p->server, EV_READ);
    if (s == p->server && !p->complete) bufferevent_enable(p->client, EV_READ);
}

static void received(Stream *, void *);
static void watch(Stream *s, Pair *p) {
    bufferevent_setcb(s, received, drained, events, p);
    bufferevent_setwatermark(s, EV_READ, 1, LIMIT);
    bufferevent_setwatermark(s, EV_WRITE, LIMIT / 2, 0);
    bufferevent_set_timeouts(s, &timeout, &timeout);
    bufferevent_enable(s, EV_READ | EV_WRITE);
}

static int pause_request(llhttp_t *parser) { (void)parser; return HPE_PAUSED; }

static int begin(Pair *p, struct evbuffer *in) {
    struct evbuffer_ptr end = evbuffer_search(in, "\r\n\r\n", 4, NULL);
    if (end.pos < 0) return evbuffer_get_length(in) >= LIMIT ? 431 : -1;
    size_t len = end.pos + 4;
    char *data = (char *)evbuffer_pullup(in, len);
    llhttp_init(&p->parser, HTTP_REQUEST, &settings);
    llhttp_errno_t rc = llhttp_execute(&p->parser, data, len);
    if (rc != HPE_OK && rc != HPE_PAUSED) return 400;
    char table[LIMIT], output[2 * LIMIT];
    FILE *file = fopen("/routes/table", "r");
    if (!file) return 503;
    size_t n = fread(table, 1, sizeof table, file);
    int invalid = ferror(file) || !feof(file);
    fclose(file);
    if (invalid) return 503;
    int status = edge_route(data, len, table, n, ctx != NULL, output, sizeof output);
    if (status != 200 && status != 101) return status ? status : 500;
    p->upgrade = status == 101;
    p->complete = rc == HPE_PAUSED && !p->upgrade;
    evbuffer_drain(in, len);
    char *port = output + strlen(output) + 1, *request = port + strlen(port) + 1;
    p->server = bufferevent_socket_new(loop, -1, BEV_OPT_CLOSE_ON_FREE | BEV_OPT_DEFER_CALLBACKS);
    if (!p->server) return 503;
    watch(p->server, p);
    if (bufferevent_socket_connect_hostname(p->server, dns, AF_INET, output, atoi(port))) return 502;
    bufferevent_write(p->server, request, strlen(request));
    return 0;
}

static void received(Stream *s, void *arg) {
    Pair *p = arg;
    if (p->closing) return;
    struct evbuffer *in = bufferevent_get_input(s);
    if (!p->server) {
        int status = begin(p, in);
        if (status < 0) return;
        if (status) { finish(p, status); return; }
    }
    Stream *to = s == p->client ? p->server : p->client;
    size_t n = evbuffer_get_length(in);
    if (s == p->client && !p->upgrade) {
        if (p->complete) { bufferevent_disable(s, EV_READ); return; }
        char *data = (char *)evbuffer_pullup(in, -1);
        if (!n) return;
        llhttp_errno_t rc = llhttp_execute(&p->parser, data, n);
        if (rc == HPE_PAUSED) {
            n = llhttp_get_error_pos(&p->parser) - data;
            p->complete = 1;
            bufferevent_disable(s, EV_READ);
        } else if (rc != HPE_OK) { destroy(p); return; }
    }
    struct evbuffer *out = bufferevent_get_output(to);
    evbuffer_remove_buffer(in, out, n);
    if (evbuffer_get_length(out) >= LIMIT) bufferevent_disable(s, EV_READ);
}

static int refresh_tls(void) {
    static struct stat last;
    struct stat st;
    const char *path = "/routes/server.pem";
    if (stat(path, &st)) return 0;
    if (ctx && st.st_ino == last.st_ino && st.st_ctim.tv_nsec == last.st_ctim.tv_nsec) return 1;
    SSL_CTX *next = SSL_CTX_new(TLS_server_method());
    if (!next || !SSL_CTX_set_min_proto_version(next, TLS1_2_VERSION) ||
        !SSL_CTX_use_certificate_chain_file(next, path) ||
        !SSL_CTX_use_PrivateKey_file(next, path, SSL_FILETYPE_PEM) || !SSL_CTX_check_private_key(next)) {
        SSL_CTX_free(next);
        return 0;
    }
    SSL_CTX_free(ctx);
    ctx = next;
    last = st;
    return 1;
}

static void accept_client(struct evconnlistener *l, int fd, struct sockaddr *addr, int len, void *arg) {
    (void)l; (void)addr; (void)len; (void)arg;
    if (active >= 512 || (ctx && !refresh_tls())) { close(fd); return; }
    Pair *p = calloc(1, sizeof *p);
    if (!p) { close(fd); return; }
    int opts = BEV_OPT_CLOSE_ON_FREE | BEV_OPT_DEFER_CALLBACKS;
    SSL *ssl = ctx ? SSL_new(ctx) : NULL;
    if (ssl) p->client = bufferevent_openssl_socket_new(loop, fd, ssl, BUFFEREVENT_SSL_ACCEPTING, opts);
    else if (!ctx) p->client = bufferevent_socket_new(loop, fd, opts);
    if (!p->client) { free(p); close(fd); return; }
    active++;
    watch(p->client, p);
}

int edge_run(void) {
    signal(SIGPIPE, SIG_IGN);
    llhttp_settings_init(&settings);
    settings.on_message_complete = pause_request;
    loop = event_base_new();
    if (!loop || !(dns = evdns_base_new(loop, 1))) return 1;
    if (getenv("HTTPS") && !refresh_tls()) return 1;
    struct sockaddr_in addr = {.sin_family = AF_INET, .sin_port = htons(8080)};
    if (!evconnlistener_new_bind(loop, accept_client, NULL, LEV_OPT_CLOSE_ON_FREE | LEV_OPT_REUSEABLE,
                                 128, (struct sockaddr *)&addr, sizeof addr)) return 1;
    return event_base_dispatch(loop);
}
