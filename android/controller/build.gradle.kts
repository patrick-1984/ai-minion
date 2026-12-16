// The Minion controller (ACTION-PLAN "One-time setup and authority" items 2-4): a small, separately signed
// Android package with its own UID that holds device owner on a fully managed device. No shell, no tmux, no
// native code: it installs the signed Worker during setup, commits managed installs and runs managed package
// operations, each only with the Hub's signed authorization.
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
// The release signing certificate: the controller installs only a Worker signed with exactly this certificate,
// and Android's provisioning accepts only a controller signed with it (the Hub's QR code names it).
val signingCert = rootProject.file("signing-cert.sha256").readText().trim().lowercase()
require(Regex("[0-9a-f]{64}").matches(signingCert)) { "android/signing-cert.sha256 must hold one SHA-256 in hex" }
// The optional paired adb path (device control, design docs/minion-android-adb/DESIGN.md), moved here from the
// Minion app (Codex verdict 5, D18): the pairing UI, the adb key, SPAKE2 (BoringSSL) and the provenance provider
// live in the controller's UID. The release build always has it (scripts/android/build-controller-apk.sh passes
// -PminionDeviceControl=true and verify-apk.sh --controller requires SPAKE2 for both ABIs); a development build
// without the NDK leaves it out.
val deviceControl = providers.gradleProperty("minionDeviceControl").map { it == "true" }.getOrElse(false)

android {
    namespace = "cc.nasz.minion.controller"
    compileSdk = 35
    buildToolsVersion = "35.0.0"

    defaultConfig {
        applicationId = "cc.nasz.minion.controller"
        minSdk = 29
        targetSdk = 35
        versionCode = (major * 10_000_000 + minor * 100_000 + patch * 1_000 + rc).toInt()
        versionName = minionVersion
        buildConfigField("String", "SIGNING_CERT_SHA256", "\"$signingCert\"")
        buildConfigField("boolean", "DEVICE_CONTROL", deviceControl.toString())
    }

    buildFeatures {
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    sourceSets.named("main") {
        // The contract shared with the Minion app.
        kotlin.srcDir("../shared/kotlin")
    }

    if (deviceControl) {
        ndkVersion = "28.2.13676358"
        // The same two ABIs as the Minion app (verify-apk.sh --controller checks both).
        defaultConfig.ndk.abiFilters += listOf("arm64-v8a", "armeabi-v7a")
        // Overlay manifest: provider, pairing activity, SYSTEM_ALERT_WINDOW. Both build types get it.
        for (type in listOf("debug", "release")) {
            sourceSets.named(type) { manifest.srcFile("src/deviceControl/AndroidManifest.xml") }
        }
        // Licence notice of the BoringSSL code inside libminion_spake2.so (assets/licenses/boringssl-LICENSE.txt).
        sourceSets.named("main") { assets.srcDir("src/deviceControl/assets") }
        externalNativeBuild.cmake {
            path = file("src/main/cpp/CMakeLists.txt")
            version = "3.31.6"
        }
        // Optional offline checkout of the pinned BoringSSL tag (else CMake downloads it and checks the hash).
        providers.gradleProperty("minionBoringsslDir").orNull?.let { dir ->
            defaultConfig.externalNativeBuild.cmake.arguments += "-DMINION_BORINGSSL_DIR=$dir"
        }
    }

    testOptions.unitTests.all { test ->
        providers.gradleProperty("minionSpake2HostLib").orNull?.let { test.systemProperty("minion.spake2.lib", it) }
    }
}

dependencies {
    testImplementation("junit:junit:4.13.2")
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

// Without device control the SPAKE2 library never goes into the APK.
if (!deviceControl) {
    androidComponents.onVariants { variant -> variant.packaging.jniLibs.excludes.add("**/libminion_spake2.so") }
}
