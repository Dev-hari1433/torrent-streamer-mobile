plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

val engineAar = rootProject.layout.projectDirectory.file("engine/build/torrentengine.aar")

android {
    namespace = "io.github.devhari1433.torrentstreamer"
    compileSdk = libs.versions.compileSdk.get().toInt()
    ndkVersion = libs.versions.ndk.get()

    defaultConfig {
        applicationId = "io.github.devhari1433.torrentstreamer"
        minSdk = libs.versions.minSdk.get().toInt()
        targetSdk = libs.versions.compileSdk.get().toInt()
        versionCode = 2
        versionName = "1.0.0"
    }

    // One small APK for phones, and one that also has the libraries for PCs and emulators.
    splits {
        abi {
            isEnable = true
            reset()
            include("arm64-v8a")
            isUniversalApk = true
        }
    }

    packaging {
        // The decoder also comes for 32 bits, which the engine does not support. With it
        // Android would install the app on phones where it cannot start.
        jniLibs.excludes += listOf("lib/armeabi-v7a/**", "lib/x86/**")
    }

    val releaseKey = providers.environmentVariable("KEYSTORE_FILE").orNull
    if (releaseKey != null) {
        signingConfigs.create("release") {
            storeFile = file(releaseKey)
            storePassword = providers.environmentVariable("KEYSTORE_PASSWORD").get()
            keyAlias = providers.environmentVariable("KEY_ALIAS").get()
            keyPassword = providers.environmentVariable("KEY_PASSWORD").get()
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            // Only the release workflow has the real key. Other builds are for tests.
            signingConfig = signingConfigs.getByName(if (releaseKey != null) "release" else "debug")
        }
    }

    // The build runs on JDK 21; the bytecode target stays at 17. Kotlin follows it.
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    testOptions {
        // Media3 calls a few Android helpers whose result does not matter here.
        unitTests.isReturnDefaultValues = true
    }
}

val checkEngine = tasks.register("checkEngine") {
    val aar = engineAar.asFile
    doLast {
        check(aar.exists()) { "Missing $aar. Run scripts/build-engine.sh first." }
    }
}
tasks.named("preBuild") { dependsOn(checkEngine) }

dependencies {
    implementation(files(engineAar))

    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.material3)
    implementation(libs.activity.compose)
    implementation(libs.core.ktx)
    implementation(libs.lifecycle.runtime.compose)
    implementation(libs.lifecycle.viewmodel.compose)
    implementation(libs.datastore.preferences)
    implementation(libs.coroutines.android)
    implementation(libs.serialization.json)

    implementation(libs.media3.exoplayer)
    implementation(libs.media3.session)
    implementation(libs.media3.ui)
    implementation(libs.media3.ffmpeg)
    constraints {
        implementation(libs.guava) { because("the version that Media3 asks for has GHSA-xxph-c9ww-hj94") }
    }

    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
}
