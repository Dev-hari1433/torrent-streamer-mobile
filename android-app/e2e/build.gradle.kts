plugins {
    alias(libs.plugins.android.test)
}

// Tests the finished APK from another process, so that it can be the minified release.
android {
    namespace = "io.github.devhari1433.torrentstreamer.e2e"
    compileSdk = libs.versions.compileSdk.get().toInt()
    targetProjectPath = ":app"
    experimentalProperties["android.experimental.self-instrumenting"] = true

    defaultConfig {
        minSdk = libs.versions.minSdk.get().toInt()
        targetSdk = libs.versions.compileSdk.get().toInt()
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation(libs.junit)
    implementation(libs.test.runner)
    implementation(libs.test.junit)
    implementation(libs.uiautomator)
}
