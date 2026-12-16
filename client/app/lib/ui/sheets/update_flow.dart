// "Check for updates" (1.0.7): settings row → GitHub check → dialog.
// 1.0.14: the Download button opens the APK link of the installed variant
// in the browser (release page as fallback); the app no longer downloads or
// installs APKs itself, so it does not need REQUEST_INSTALL_PACKAGES (which
// made Google Play Protect warn).
import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../core/app_state.dart';
import '../../core/contact.dart' show ExternalUrlOpener;
import '../../core/native.dart';
import '../../core/update_check.dart';
import '../../l10n/strings.dart';
import '../../theme/palette.dart';
import '../widgets/glass.dart';

bool _running = false;

/// Makes the GitHub client (replaced in tests).
@visibleForTesting
UpdateClient Function() updateClientFactory = UpdateClient.new;

/// Opens a link outside the app (the browser); replaced in tests.
@visibleForTesting
ExternalUrlOpener updateUrlOpener = (uri, mode) => launchUrl(uri, mode: mode);

/// Runs the whole update flow from [context] (a page under the app's
/// navigator). [client] and [native] are replaceable for tests.
Future<void> checkForUpdates(BuildContext context, {UpdateClient? client, Native? native}) async {
  if (_running) return;
  _running = true;
  try {
    await _flow(context, client ?? updateClientFactory(), native ?? Native.instance);
  } finally {
    _running = false;
  }
}

String updateErrorText(S s, Object e) {
  if (e is UpdateError) {
    final key = 'update.err.${e.code}';
    final t = s.t(key);
    if (t == key) return s.t('update.err.badResponse');
    if (e.code == 'assetMissing') return t.replaceAll('{v}', e.detail);
    if (e.code == 'install' || e.code == 'verifyFailed' || e.code == 'storage') {
      return t.replaceAll('{e}', e.detail.isEmpty ? '?' : e.detail);
    }
    if (e.code == 'checksumMismatch') {
      final parts = e.detail.split('/');
      return t
          .replaceAll('{exp}', parts.isNotEmpty && parts[0].isNotEmpty ? parts[0] : '?')
          .replaceAll('{got}', parts.length > 1 && parts[1].isNotEmpty ? parts[1] : '?');
    }
    if (e.code == 'sizeMismatch') return t.replaceAll('{e}', e.detail.isEmpty ? '?' : e.detail);
    return t;
  }
  return s.t('update.err.network');
}

Future<void> _flow(BuildContext context, UpdateClient client, Native native) async {
  final s = S.of(context);
  final app = AppScope.read(context);
  final nav = Navigator.of(context);
  final messenger = ScaffoldMessenger.of(context);
  var current = '${app.device['appVersion'] ?? ''}';
  if (current.isEmpty) current = '${(await native.deviceInfo())['appVersion'] ?? ''}';

  // 1. Check.
  final checking = _BusyDialog.show(nav, s.t('update.checking'));
  UpdateCheck r;
  try {
    r = await client.check(current);
  } catch (e) {
    checking.close();
    toastOn(messenger, updateErrorText(s, e), error: true);
    return;
  }
  checking.close();
  if (!r.hasUpdate) {
    toastOn(messenger, s.t('update.latest'));
    return;
  }
  final rel = r.latest!;
  if (!nav.mounted) return;

  // 2. Ask.
  final go = await showDialog<bool>(
    context: nav.context,
    builder: (ctx) => AlertDialog(
      key: const ValueKey('update-dialog'),
      title: Text(s.f('update.available', {'v': rel.version.toString()})),
      content: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: MediaQuery.sizeOf(ctx).height * 0.45),
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(s.f('update.current', {'v': current.isEmpty ? '?' : current}),
                style: TextStyle(color: Palette.muted, fontSize: 12.5)),
            const SizedBox(height: Gap.m),
            Text(notesSnippet(rel.notes, s.lang), style: TextStyle(color: Palette.text2, fontSize: 13, height: 1.55)),
            const SizedBox(height: Gap.m),
            Text(s.t('update.browserHint'),
                key: const ValueKey('update-hint'), style: TextStyle(color: Palette.muted, fontSize: 12.5, height: 1.5)),
          ]),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: Text(s.t('update.later'))),
        FilledButton(
            key: const ValueKey('update-go'), onPressed: () => Navigator.pop(ctx, true), child: Text(s.t('update.download'))),
      ],
    ),
  );
  if (go != true) return;

  // 3. Open the APK of the installed variant in the browser (no fallback to
  // another variant); the release page when the variant is unknown, the
  // release has no file for it, or the APK link could not be opened.
  ApkVariant? variant;
  try {
    variant = variantFromLibAbis(await native.installedAbis());
  } catch (_) {}
  final links = updateLinksFor(rel, variant);
  for (var i = 0; i < links.length; i++) {
    var ok = false;
    try {
      ok = await updateUrlOpener(links[i], LaunchMode.externalApplication);
    } catch (_) {}
    if (ok) {
      final apk = i == 0 && links.length > 1;
      toastOn(messenger, s.t(apk ? 'update.opened' : 'update.pageOpened'));
      return;
    }
  }
  toastOn(messenger, s.t('update.err.openFailed'), error: true);
}

class _DialogHandle {
  _DialogHandle(this.nav);
  final NavigatorState nav;
  bool _open = true;
  void close() {
    if (!_open) return;
    _open = false;
    if (nav.mounted) nav.pop();
  }
}

abstract final class _BusyDialog {
  static _DialogHandle show(NavigatorState nav, String text) {
    final h = _DialogHandle(nav);
    showDialog<void>(
      context: nav.context,
      barrierDismissible: false,
      builder: (ctx) => PopScope(
        canPop: false,
        child: AlertDialog(
          key: const ValueKey('update-checking'),
          content: Row(children: [
            const SizedBox(width: 22, height: 22, child: CircularProgressIndicator(strokeWidth: 2.4)),
            const SizedBox(width: Gap.l),
            Expanded(child: Text(text)),
          ]),
        ),
      ),
    ).whenComplete(() => h._open = false);
    return h;
  }
}

