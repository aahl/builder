plugins {
    id("com.android.application")
}

android {
    namespace = "xiaoai.lx04.agent"
    compileSdk {
        version = release(37)
    }

    defaultConfig {
        applicationId = "xiaoai.lx04.agent"
        minSdk = 27
        targetSdk = 37
        versionCode = 1
        versionName = "0.1.0"
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_11
        targetCompatibility = JavaVersion.VERSION_11
    }
}
