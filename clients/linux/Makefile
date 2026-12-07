# minion-thin for Linux and OpenWrt.
#   make                      plain sockets (http:// and ws:// Hub URLs)
#   make MBEDTLS=1            TLS through mbedTLS 3.x (https:// and wss://), as on OpenWrt
#   make test                 core unit tests (needs python3 and the repository's golden vectors)
#   make tests                build the unit tests only (for running them under qemu)
CORE    ?= ../core
REPO    ?= ../..
CC      ?= cc
CFLAGS  ?= -Os
WERROR  ?= -Werror
MT_CFLAGS = $(CFLAGS) -std=c99 -Wall -Wextra $(WERROR) -ffunction-sections -fdata-sections -I$(CORE)
MT_LDFLAGS = $(LDFLAGS) -Wl,--gc-sections
MT_LDLIBS = $(LDLIBS) -lutil
SRCS     = main.c $(CORE)/mt_worker.c $(CORE)/mt_ws.c $(CORE)/mt_proto.c $(CORE)/mt_crypto.c $(CORE)/mt_enc.c \
           $(CORE)/mt_json.c $(CORE)/mt_vt.c $(CORE)/mt_keys.c $(CORE)/mt_mlkem.c \
           $(CORE)/third_party/monocypher/monocypher.c $(CORE)/third_party/monocypher/monocypher-ed25519.c
ifeq ($(MBEDTLS),1)
MT_CFLAGS += -DMT_WITH_MBEDTLS
MT_LDLIBS += -lmbedtls -lmbedx509 -lmbedcrypto
endif
BUILD   ?= build$(if $(filter 1,$(MBEDTLS)),-tls,)
# Headers and the vendored sources that the core includes (mt_mlkem.c includes the whole of mlkem-native): a change
# to any of them rebuilds the Worker and the tests.
DEPS     = $(wildcard $(CORE)/*.h) $(shell find $(CORE)/third_party -type f \( -name '*.c' -o -name '*.h' -o -name '*.inc' \))
# The list of those files, rewritten only when it changes: a removed file changes the list, so the binaries are
# built again (and fail on a missing include) instead of passing with the old build.
DEPLIST  = $(BUILD)/deps.list
# The repository's golden vectors that gen_vectors.py turns into vectors.h.
VECTORS  = $(REPO)/internal/identity/testdata/hub_cert_vectors.json $(REPO)/internal/identity/testdata/vectors.json \
           $(REPO)/internal/transport/testdata/handshake_vectors.json $(REPO)/internal/transport/testdata/kem_member_vectors.json

all: $(BUILD)/minion-thin

$(DEPLIST): FORCE
	@mkdir -p $(BUILD)
	@printf '%s\n' $(sort $(DEPS)) > $@.tmp; if cmp -s $@.tmp $@; then rm -f $@.tmp; else mv $@.tmp $@; fi

$(BUILD)/minion-thin: $(SRCS) $(DEPS) $(DEPLIST)
	@mkdir -p $(BUILD)
	$(CC) $(MT_CFLAGS) -D_GNU_SOURCE $(MT_LDFLAGS) -o $@ $(SRCS) $(MT_LDLIBS)

TESTCORE = $(CORE)/mt_proto.c $(CORE)/mt_crypto.c $(CORE)/mt_enc.c $(CORE)/mt_json.c $(CORE)/mt_mlkem.c \
           $(CORE)/third_party/monocypher/monocypher.c $(CORE)/third_party/monocypher/monocypher-ed25519.c

tests: $(BUILD)/test_proto $(BUILD)/test_vt $(BUILD)/test_keys

test: tests
	$(BUILD)/test_proto && $(BUILD)/test_vt && $(BUILD)/test_keys

$(BUILD)/vectors.h: $(CORE)/tests/gen_vectors.py $(VECTORS)
	@mkdir -p $(BUILD)
	python3 -I $(CORE)/tests/gen_vectors.py $(REPO) $@

$(BUILD)/test_proto: $(CORE)/tests/test_proto.c $(TESTCORE) $(DEPS) $(DEPLIST) $(BUILD)/vectors.h
	$(CC) $(MT_CFLAGS) -I$(BUILD) -o $@ $(CORE)/tests/test_proto.c $(TESTCORE)
$(BUILD)/test_vt: $(CORE)/tests/test_vt.c $(CORE)/mt_vt.c $(TESTCORE) $(DEPS) $(DEPLIST)
	$(CC) $(MT_CFLAGS) -o $@ $(CORE)/tests/test_vt.c $(CORE)/mt_vt.c $(TESTCORE)
$(BUILD)/test_keys: $(CORE)/tests/test_keys.c $(CORE)/mt_keys.c $(TESTCORE) $(DEPS) $(DEPLIST)
	$(CC) $(MT_CFLAGS) -o $@ $(CORE)/tests/test_keys.c $(CORE)/mt_keys.c $(TESTCORE)

clean:
	rm -rf $(BUILD)

.PHONY: all tests test clean FORCE
