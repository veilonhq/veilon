package app.veilon

import android.content.Context
import java.util.zip.ZipFile

/**
 * In-app update helper. Since 1.0.14 the app no longer downloads or installs
 * APKs itself (no REQUEST_INSTALL_PACKAGES, no FileProvider): the Dart side
 * checks GitHub and opens the APK link of the installed variant in the
 * browser; the user installs it from there. Only the installed variant is
 * read here.
 */
object AppUpdate {
    /**
     * ABI folders (lib/<abi>/) in the installed APK(s): arm64-v8a only = the
     * arm64 split, armeabi-v7a only = the v7a split, both = universal.
     */
    fun installedAbis(ctx: Context): List<String> {
        val ai = ctx.applicationInfo
        val files = listOfNotNull(ai.sourceDir) + (ai.splitSourceDirs?.toList() ?: emptyList())
        val abis = sortedSetOf<String>()
        for (path in files) {
            runCatching {
                ZipFile(path).use { z ->
                    val e = z.entries()
                    while (e.hasMoreElements()) {
                        val n = e.nextElement().name
                        if (n.startsWith("lib/")) {
                            val abi = n.substring(4).substringBefore('/', "")
                            if (abi.isNotEmpty() && n.endsWith(".so")) abis.add(abi)
                        }
                    }
                }
            }
        }
        return abis.toList()
    }
}
