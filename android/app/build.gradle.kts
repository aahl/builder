plugins {
    id("com.android.application")
}

// Fixed public AOSP testkey created by scripts/make-aosp-keystore.sh; never committed.
val aospKeystoreFile = rootProject.file("aosp-testkey.jks")
val hasAospSigning: Boolean = aospKeystoreFile.isFile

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

    signingConfigs {
        create("aosp") {
            storeFile = rootProject.file("aosp-testkey.jks")
            storePassword = "android"
            keyAlias = "aosp-testkey"
            keyPassword = "android"
        }
    }

    buildTypes {
        debug {
            if (hasAospSigning) {
                signingConfig = signingConfigs.getByName("aosp")
            }
        }
        release {
            if (hasAospSigning) {
                signingConfig = signingConfigs.getByName("aosp")
            }
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_11
        targetCompatibility = JavaVersion.VERSION_11
    }
}
