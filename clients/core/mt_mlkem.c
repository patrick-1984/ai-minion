/* Minion thin Worker: ML-KEM-1024 (FIPS 203) from the vendored mlkem-native 2.0.0, built as one compilation unit.
 *
 * Only the deterministic ("derand") entry points are used: the caller draws the randomness from the platform, so
 * mlkem-native needs no randombytes(). Its large intermediate buffers (polynomial vectors and the matrix, about
 * 25 KB) come from the heap instead of the stack (MLK_CONFIG_CUSTOM_ALLOC_FREE), so that the ESP32 Worker task keeps
 * a small stack; mlkem-native zeroizes each buffer before it is freed and fails cleanly when malloc fails. */
#include <stdlib.h>

#include "mt_crypto.h"

/* mlkem-native declares its polynomial types 32-byte aligned (MLK_DEFAULT_ALIGN); malloc guarantees less (8 or 16
 * bytes). Over-allocate, align up and keep the pointer malloc returned just below the aligned block. */
#define MT_MLKEM_ALIGN 32
static void *mt_mlkem_alloc(size_t n)
{
	unsigned char *raw = malloc(n + MT_MLKEM_ALIGN + sizeof(void *));
	uintptr_t a;
	if (!raw)
		return NULL;
	a = ((uintptr_t)(raw + sizeof(void *)) + (MT_MLKEM_ALIGN - 1)) & ~(uintptr_t)(MT_MLKEM_ALIGN - 1);
	((void **)a)[-1] = raw;
	return (void *)a;
}

static void mt_mlkem_free(void *p)
{
	if (p)
		free(((void **)p)[-1]);
}

#define MLK_CONFIG_PARAMETER_SET 1024
#define MLK_CONFIG_NAMESPACE_PREFIX mt_mlkem
#define MLK_CONFIG_INTERNAL_API_QUALIFIER static
#define MLK_CONFIG_NO_RANDOMIZED_API
#define MLK_CONFIG_CUSTOM_ALLOC_FREE
#define MLK_CUSTOM_ALLOC(v, T, N) T *(v) = (T *)mt_mlkem_alloc(sizeof(T) * (N))
#define MLK_CUSTOM_FREE(v, T, N) mt_mlkem_free(v)
/* the upstream default configuration, found through the include path of the core directory */
#define MLK_CONFIG_FILE "third_party/mlkem-native/mlkem/mlkem_native_config.h"
#include "third_party/mlkem-native/mlkem/mlkem_native.c"
#include "third_party/mlkem-native/mlkem/mlkem_native.h"

int mt_mlkem1024_keypair(uint8_t ek[MT_MLKEM1024_EK], uint8_t dk[MT_MLKEM1024_DK], const uint8_t seed[64])
{
	return mt_mlkem_keypair_derand(ek, dk, seed) == 0 ? 0 : -1;
}

int mt_mlkem1024_encaps(uint8_t ct[MT_MLKEM1024_CT], uint8_t ss[32], const uint8_t ek[MT_MLKEM1024_EK],
                        const uint8_t m[32])
{
	return mt_mlkem_enc_derand(ct, ss, ek, m) == 0 ? 0 : -1;
}

int mt_mlkem1024_decaps(uint8_t ss[32], const uint8_t ct[MT_MLKEM1024_CT], const uint8_t dk[MT_MLKEM1024_DK])
{
	return mt_mlkem_dec(ss, ct, dk) == 0 ? 0 : -1;
}
