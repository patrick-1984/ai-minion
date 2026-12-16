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
}

dependencies {
    testImplementation("junit:junit:4.13.2")
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}
