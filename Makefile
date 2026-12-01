PREFIX = /usr/local
BINDIR = $(PREFIX)/bin
MANDIR = $(PREFIX)/share/man/man1
GO = go
# The config goes to whoever ran make, also under sudo.
CONFUSER = $(or $(SUDO_USER),$(USER))
CONFDIR = $(shell getent passwd $(CONFUSER) | cut -d: -f6)/.config/raf

all: build

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '-s -w' -o raf .

test:
	$(GO) vet ./...
	$(GO) test ./...

# install only copies. Build first with make.
install:
	@test -f raf || { echo "run make first" >&2; exit 1; }
	mkdir -p $(DESTDIR)$(BINDIR) $(DESTDIR)$(MANDIR)
	cp -f raf $(DESTDIR)$(BINDIR)/raf
	chmod 755 $(DESTDIR)$(BINDIR)/raf
	cp -f doc/raf.1 $(DESTDIR)$(MANDIR)/raf.1
	chmod 644 $(DESTDIR)$(MANDIR)/raf.1
	install -d -m 700 -o $(CONFUSER) -g $$(id -gn $(CONFUSER)) $(CONFDIR)
	f=$(CONFDIR)/config; test -e $$f && f=$$f.new; \
	install -m 600 -o $(CONFUSER) -g $$(id -gn $(CONFUSER)) doc/config $$f

uninstall:
	rm -f $(DESTDIR)$(BINDIR)/raf $(DESTDIR)$(MANDIR)/raf.1

clean:
	rm -f raf

.PHONY: all build test install uninstall clean
