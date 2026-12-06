mlkem-native 2.0.0 (https://github.com/pq-code-package/mlkem-native, tag v2.0.0, commit
d1b2fe782888bdb761a50336012923180be7f502): the portable C library from mlkem/, unmodified. Left out: the
optional native backends (mlkem/src/native/, mlkem/src/fips202/native/) and mlkem/mlkem_native_asm.S, which this
build never enables. LICENSE is the upstream file as shipped (Apache-2.0 OR ISC OR MIT for mlkem/*). The thin
Worker builds it as one compilation unit through ../../mt_mlkem.c, configured there for ML-KEM-1024.
