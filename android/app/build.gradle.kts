plugins {
    id("com.android.application") version "8.9.2"
    id("org.jetbrains.kotlin.android") version "2.1.21"
}

val minionVersion = providers.gradleProperty("minionVersion").orElse("0.0.0-rc.1").get()
val parts = Regex("""(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-rc\.([1-9][0-9]*))?""")
    .matchEntire(minionVersion)?.groupValues ?: error("Expected a Minion version X.Y.Z or X.Y.Z-rc.N")
val (major, minor, patch) = parts.subList(1, 4).map(String::toLong)
val rc = parts[4].ifEmpty { "999" }.toLong()
require(major <= 209 && minor <= 99 && patch <= 99 && (parts[4].isEmpty() || rc <= 998)) {
    "The Minion version does not fit the Android version code"
}
val nativePackage = providers.gradleProperty("minionNativePackage").map(::file)
// The release signing certificate (SHA-256 of its DER encoding). The updater
// installs only APKs signed with exactly this certificate.
val signingCert = rootProject.file("signing-cert.sha256").readText().trim().lowercase()
require(Regex("[0-9a-f]{64}").matches(signingCert)) { "android/signing-cert.sha256 must hold one SHA-256 in hex" }
// Device control (on-device adb pairing) moved into the Minion controller (android/controller, Codex verdict 5, D18):
// the app has no adb key, no pairing and no SPAKE2 library; it relays the Worker's bridge connections to the
// controller (BridgeRelay.kt).

android {
    namespace = "cc.nasz.minion"
    compileSdk = 35
    buildToolsVersion = "35.0.0"

    defaultConfig {
        applicationId = "cc.nasz.minion"
        minSdk = 29
        targetSdk = 35
        versionCode = (major * 10_000_000 + minor * 100_000 + patch * 1_000 + rc).toInt()
        versionName = minionVersion
        ndk.abiFilters += listOf("arm64-v8a", "armeabi-v7a")
        buildConfigField("String", "SIGNING_CERT_SHA256", "\"$signingCert\"")
    }

    buildFeatures {
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    sourceSets.named("main") {
        // The contract shared with the Minion controller (android/controller).
        kotlin.srcDir("../shared/kotlin")
        if (nativePackage.isPresent) {
            jniLibs.srcDir(nativePackage.get().resolve("lib"))
            assets.srcDir(nativePackage.get().resolve("assets"))
        }
    }

    packaging.jniLibs {
        // Package Manager extracts the PIEs into APK-owned nativeLibraryDir.
        // These are already stripped and still contain Go build information.
        useLegacyPackaging = true
        keepDebugSymbols += "**/lib*.so"
    }
}

dependencies {
    // The QR decoder of the scan screen (pure Java, no Google Play services).
    implementation("com.google.zxing:core:3.5.3")
    testImplementation("junit:junit:4.13.2")
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

// The SPAKE2 library is the controller's (android/controller); it never goes into the Minion app.
androidComponents.onVariants { variant -> variant.packaging.jniLibs.excludes.add("**/libminion_spake2.so") }
