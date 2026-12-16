// 1.0.14: fewer Google Play Protect triggers.
// - Manifest: no REQUEST_INSTALL_PACKAGES, no QUERY_ALL_PACKAGES (split
//   tunneling sees launcher apps through <queries> MAIN/LAUNCHER), boot
//   receiver not exported, no FileProvider, unused zxing CaptureActivity
//   removed; exported components protected by the system permissions.
// - Updater: still checks client-latest on GitHub, but Download opens the
//   APK of the installed variant in the browser (release page as fallback);
//   nothing is downloaded or installed by the app.
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:url_launcher/url_launcher.dart';
import 'package:veilon/core/app_state.dart';
import 'package:veilon/core/update_check.dart';
import 'package:veilon/l10n/strings.dart';
import 'package:veilon/main.dart';
import 'package:veilon/ui/pages/per_app_page.dart';
import 'package:veilon/ui/pages/settings_page.dart';
import 'package:veilon/ui/sheets/update_flow.dart';
import 'package:veilon/ui/shell.dart';

import 'helpers.dart';

const _manifestPath = 'android/app/src/main/AndroidManifest.xml';
const _kotlinDir = 'android/app/src/main/kotlin/app/veilon';
const _dl = 'https://github.com/veilonhq/veilon/releases/download/client-latest';
const _page = 'https://github.com/veilonhq/veilon/releases/tag/client-latest';

Map<String, Object?> _asset(String name, {String? url}) =>
    {'name': name, 'size': 31000000, 'browser_download_url': url ?? '$_dl/$name'};

Map<String, Object?> _release({
  String version = '1.0.14',
  List<String> variants = const ['arm64-v8a', 'armeabi-v7a', 'universal'],
  Map<String, String> urls = const {},
  String htmlUrl = _page,
}) =>
    {
      'tag_name': 'client-latest',
      'name': 'Veilon Client',
      'draft': false,
      'prerelease': false,
      'html_url': htmlUrl,
      'body': '## فارسی\n\nکمتر شدن هشدار Play Protect.\n\n## English\n\nFewer Play Protect warnings.\n\nVersion: $version\n',
      'assets': [
        for (final v in variants) _asset('veilon-client-$v.apk', url: urls[v]),
        _asset('checksums.txt'),
      ],
    };

/// The `<tag ...>` element (opening tag through its end) whose android:name is [name].
String _element(String xml, String tag, String name) {
  final re = RegExp('<$tag\\b[^>]*android:name="${RegExp.escape(name)}"[^>]*?(/>|>[\\s\\S]*?</$tag>)');
  final m = re.firstMatch(xml);
  expect(m, isNotNull, reason: '$tag $name not in the manifest');
  return m![0]!;
}

String _openTag(String element) => element.substring(0, element.indexOf('>') + 1);

class _Client extends UpdateClient {
  _Client(this.release);
  final Map<String, Object?> release;
  int downloads = 0;
  int checksumFetches = 0;

  @override
  Future<UpdateCheck> check(String currentVersion) async {
    final r = clientReleaseFrom(release);
    if (r == null) throw const UpdateError('noRelease');
    return UpdateCheck(SemVer.tryParse(currentVersion) ?? const SemVer(0, 0, 0), r);
  }

  @override
  Future<String> fetchChecksums(ClientRelease r) async {
    checksumFetches++;
    return '';
  }

  @override
  Future<void> download(ReleaseAsset a, String path, {Progress? onProgress, bool Function()? cancelled}) async => downloads++;
}

void main() {
  group('manifest (Play Protect)', () {
    late String xml;
    setUpAll(() => xml = File(_manifestPath).readAsStringSync());

    test('no REQUEST_INSTALL_PACKAGES, no QUERY_ALL_PACKAGES, no other sensitive permission', () {
      final perms = RegExp(r'<uses-permission\s+android:name="([^"]+)"').allMatches(xml).map((m) => m[1]!).toSet();
      expect(perms, isNot(contains('android.permission.REQUEST_INSTALL_PACKAGES')));
      expect(perms, isNot(contains('android.permission.QUERY_ALL_PACKAGES')));
      expect(xml.contains('REQUEST_INSTALL_PACKAGES" '), isFalse);
      expect(xml.contains('android:name="android.permission.QUERY_ALL_PACKAGES"'), isFalse);
      expect(perms, {
        'android.permission.INTERNET',
        'android.permission.ACCESS_NETWORK_STATE',
        'android.permission.CHANGE_NETWORK_STATE',
        'android.permission.FOREGROUND_SERVICE',
        'android.permission.FOREGROUND_SERVICE_SPECIAL_USE',
        'android.permission.POST_NOTIFICATIONS',
        'android.permission.RECEIVE_BOOT_COMPLETED',
        'android.permission.CAMERA',
      });
      for (final p in [
        'READ_SMS', 'RECEIVE_SMS', 'SEND_SMS', 'READ_CONTACTS', 'READ_CALL_LOG', 'ACCESS_FINE_LOCATION',
        'SYSTEM_ALERT_WINDOW', 'BIND_ACCESSIBILITY_SERVICE', 'BIND_NOTIFICATION_LISTENER_SERVICE',
        'READ_EXTERNAL_STORAGE', 'WRITE_EXTERNAL_STORAGE', 'MANAGE_EXTERNAL_STORAGE', 'REQUEST_DELETE_PACKAGES',
      ]) {
        expect(xml.contains(p), isFalse, reason: p);
      }
    });

    test('<queries> lists MAIN/LAUNCHER so split tunneling still sees user apps', () {
      final q = RegExp(r'<queries>([\s\S]*?)</queries>').firstMatch(xml);
      expect(q, isNotNull);
      final intents = RegExp(r'<intent>([\s\S]*?)</intent>').allMatches(q![1]!).map((m) => m[1]!).toList();
      expect(
          intents.any((i) =>
              i.contains('android:name="android.intent.action.MAIN"') &&
              i.contains('android:name="android.intent.category.LAUNCHER"') &&
              !i.contains('<data')),
          isTrue);
      // The links the app opens still resolve (https for the updater, tg for Telegram).
      expect(intents.any((i) => i.contains('android.intent.action.VIEW') && i.contains('android:scheme="https"')), isTrue);
      expect(intents.any((i) => i.contains('android.intent.action.VIEW') && i.contains('android:scheme="tg"')), isTrue);
    });

    test('VPN service: not exported, BIND_VPN_SERVICE, specialUse with its subtype property', () {
      final e = _element(xml, 'service', '.VeilonVpnService');
      final open = _openTag(e);
      expect(open, contains('android:exported="false"'));
      expect(open, contains('android:permission="android.permission.BIND_VPN_SERVICE"'));
      expect(open, contains('android:foregroundServiceType="specialUse"'));
      expect(e, contains('android:name="android.app.PROPERTY_SPECIAL_USE_FGS_SUBTYPE"'));
      expect(e, contains('android:value="vpn"'));
    });

    test('quick settings tile: exported only behind BIND_QUICK_SETTINGS_TILE', () {
      final open = _openTag(_element(xml, 'service', '.VeilonTileService'));
      expect(open, contains('android:exported="true"'));
      expect(open, contains('android:permission="android.permission.BIND_QUICK_SETTINGS_TILE"'));
    });

    test('boot receiver: not exported, BOOT_COMPLETED only (and the code checks the action)', () {
      final e = _element(xml, 'receiver', '.BootReceiver');
      expect(_openTag(e), contains('android:exported="false"'));
      final actions = RegExp(r'<action\s+android:name="([^"]+)"').allMatches(e).map((m) => m[1]).toList();
      expect(actions, ['android.intent.action.BOOT_COMPLETED']);
      final kt = File('$_kotlinDir/BootReceiver.kt').readAsStringSync();
      expect(kt, contains('Intent.ACTION_BOOT_COMPLETED -> {}'));
      expect(kt, contains('else -> return'));
    });

    test('only the launcher activity and the tile are exported; no FileProvider; CaptureActivity removed', () {
      final exported = RegExp(r'<(activity|service|receiver|provider)\b[^>]*android:exported="true"[^>]*>')
          .allMatches(xml)
          .map((m) => RegExp(r'android:name="([^"]+)"').firstMatch(m[0]!)![1])
          .toList();
      expect(exported, ['.MainActivity', '.VeilonTileService']);
      expect(xml.contains('FileProvider'), isFalse);
      expect(xml.contains('update_paths'), isFalse);
      expect(File('android/app/src/main/res/xml/update_paths.xml').existsSync(), isFalse);
      final cap = _element(xml, 'activity', 'com.journeyapps.barcodescanner.CaptureActivity');
      expect(cap, contains('tools:node="remove"'));
    });

    test('application: no debuggable / testOnly, backup off, cleartext off', () {
      final app = RegExp(r'<application\b[^>]*>').firstMatch(xml)![0]!;
      expect(xml.contains('android:debuggable'), isFalse);
      expect(xml.contains('android:testOnly'), isFalse);
      expect(app, contains('android:allowBackup="false"'));
      expect(app, contains('android:fullBackupContent="false"'));
      expect(app, contains('android:usesCleartextTraffic="false"'));
    });

    test('Kotlin: no package installer, no FileProvider; app list merges the launcher query', () {
      final all = Directory(_kotlinDir).listSync().whereType<File>().map((f) => f.readAsStringSync()).join('\n');
      for (final s in ['canRequestPackageInstalls', 'FileProvider.getUriForFile', 'application/vnd.android.package-archive',
          'ACTION_MANAGE_UNKNOWN_APP_SOURCES', 'ACTION_INSTALL_PACKAGE', 'PackageInstaller', 'DexClassLoader', 'InMemoryDexClassLoader']) {
        expect(all.contains(s), isFalse, reason: s);
      }
      expect(File('$_kotlinDir/UpdatePaths.kt').existsSync(), isFalse);
      final main = File('$_kotlinDir/MainActivity.kt').readAsStringSync();
      expect(main, contains('pm.getInstalledApplications(0)'));
      expect(main, contains('queryIntentActivities(Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0)'));
      for (final m in ['"installApk"', '"updateDir"', '"sha256File"', '"canInstallApks"', '"openInstallPermission"']) {
        expect(main.contains(m), isFalse, reason: m);
      }
      expect(main, contains('"installedApps" -> '));
      expect(main, contains('"installedAbis" -> '));
    });
  });

  group('updateLinksFor', () {
    ClientRelease rel([Map<String, Object?>? r]) => clientReleaseFrom(r ?? _release())!;

    test('installed variant → its APK first, then the release page', () {
      expect(updateLinksFor(rel(), ApkVariant.arm64).map((u) => '$u'), ['$_dl/veilon-client-arm64-v8a.apk', _page]);
      expect(updateLinksFor(rel(), ApkVariant.armv7).map((u) => '$u'), ['$_dl/veilon-client-armeabi-v7a.apk', _page]);
      expect(updateLinksFor(rel(), ApkVariant.universal).map((u) => '$u'), ['$_dl/veilon-client-universal.apk', _page]);
    });

    test('unknown variant or missing asset → release page only (never another variant)', () {
      expect(updateLinksFor(rel(), null).map((u) => '$u'), [_page]);
      final r = rel(_release(variants: const ['armeabi-v7a', 'universal']));
      expect(updateLinksFor(r, ApkVariant.arm64).map((u) => '$u'), [_page]);
    });

    test('asset or page off the GitHub allowlist / not https → skipped / default page', () {
      final r = rel(_release(urls: {'arm64-v8a': 'https://evil.example/veilon-client-arm64-v8a.apk', 'universal': 'http://github.com/x.apk'}));
      expect(updateLinksFor(r, ApkVariant.arm64).map((u) => '$u'), [_page]);
      expect(updateLinksFor(r, ApkVariant.universal).map((u) => '$u'), [_page]);
      final p = rel(_release(htmlUrl: 'https://evil.example/release'));
      expect(updateLinksFor(p, ApkVariant.armv7).map((u) => '$u'), ['$_dl/veilon-client-armeabi-v7a.apk', _page]);
    });
  });

  group('strings', () {
    test('new and changed update strings exist in fa/en, no ZWNJ, no placeholders', () {
      for (final lang in ['fa', 'en']) {
        final s = S(lang);
        for (final k in ['update.download', 'update.browserHint', 'update.opened', 'update.pageOpened', 'update.err.openFailed', 'info.update']) {
          final v = s.t(k);
          expect(v, isNot(k), reason: '$lang $k');
          expect(v.contains('\u200c'), isFalse, reason: '$lang $k');
          expect(v.contains('{'), isFalse, reason: '$lang $k');
          expect(v.toLowerCase().contains('checksum'), isFalse, reason: '$lang $k');
        }
      }
      expect(S('fa').t('update.download'), 'دانلود');
      expect(S('en').t('update.download'), 'Download');
    });
  });

  group('updater button opens the browser', () {
    setUpAll(loadAppFonts);
    setUp(() {
      calls.clear();
      installNativeMocks();
    });
    tearDown(() {
      updateClientFactory = UpdateClient.new;
      updateUrlOpener = (u, m) async => false;
      fakeAbis = const [];
    });

    Future<AppState> openDialog(WidgetTester t, String lang, {double width = 360}) async {
      t.view.physicalSize = Size(width * 3, 780 * 3);
      t.view.devicePixelRatio = 3;
      SharedPreferences.setMockInitialValues({
        'flutter.profiles': jsonEncode([vlessReality()]),
        'flutter.settings': jsonEncode({'language': lang}),
        'flutter.selected': 'p-vless',
      });
      final state = AppState();
      await state.init();
      state.device['appVersion'] = '1.0.13';
      await t.pumpWidget(VeilonApp(state: state));
      await t.pump(const Duration(milliseconds: 500));
      Shell.goTo(t.element(find.byType(TabRail)), 3);
      await t.pump(const Duration(milliseconds: 600));
      final row = find.byKey(const ValueKey('settings-update'));
      await t.scrollUntilVisible(row, 200, scrollable: find.descendant(of: find.byType(SettingsPage), matching: find.byType(Scrollable)).first);
      await t.pump(const Duration(milliseconds: 300));
      await t.tap(find.descendant(of: row, matching: find.byIcon(Icons.system_update_rounded)));
      for (var i = 0; i < 10; i++) {
        await t.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 5)));
        await t.pump(const Duration(milliseconds: 100));
      }
      return state;
    }

    Future<void> settleTap(WidgetTester t, Finder f) async {
      await t.tap(f);
      for (var i = 0; i < 10; i++) {
        await t.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 5)));
        await t.pump(const Duration(milliseconds: 100));
      }
    }

    final cases = {
      'arm64': (['arm64-v8a'], 'veilon-client-arm64-v8a.apk'),
      'armeabi-v7a': (['armeabi-v7a'], 'veilon-client-armeabi-v7a.apk'),
      'universal': (['arm64-v8a', 'armeabi-v7a'], 'veilon-client-universal.apk'),
    };
    for (final lang in ['fa', 'en']) {
      for (final c in cases.entries) {
        testWidgets('${c.key} install → opens ${c.value.$2} in the browser ($lang)', (t) async {
          addTearDown(t.view.reset);
          final client = _Client(_release());
          updateClientFactory = () => client;
          final opened = <(Uri, LaunchMode)>[];
          updateUrlOpener = (u, m) async {
            opened.add((u, m));
            return true;
          };
          fakeAbis = c.value.$1;
          final state = await openDialog(t, lang);
          expect(find.byKey(const ValueKey('update-dialog')), findsOneWidget);
          expect(find.text(S(lang).t('update.download')), findsOneWidget);
          expect(find.text(S(lang).t('update.browserHint')), findsOneWidget);
          await settleTap(t, find.byKey(const ValueKey('update-go')));
          expect(opened, hasLength(1));
          expect('${opened.single.$1}', '$_dl/${c.value.$2}');
          expect(opened.single.$2, LaunchMode.externalApplication);
          expect(find.text(S(lang).t('update.opened')), findsOneWidget);
          // Nothing is downloaded, hashed or installed by the app.
          expect(client.downloads, 0);
          expect(client.checksumFetches, 0);
          for (final m in ['installApk', 'updateDir', 'sha256File', 'canInstallApks', 'openInstallPermission']) {
            expect(calls.where((x) => x.method == m), isEmpty, reason: m);
          }
          await t.pump(const Duration(seconds: 6));
          state.dispose();
        });
      }
    }

    testWidgets('Later → nothing opened', (t) async {
      addTearDown(t.view.reset);
      updateClientFactory = () => _Client(_release());
      var n = 0;
      updateUrlOpener = (u, m) async {
        n++;
        return true;
      };
      fakeAbis = const ['arm64-v8a'];
      final state = await openDialog(t, 'fa');
      await settleTap(t, find.text(S('fa').t('update.later')));
      expect(n, 0);
      expect(find.byKey(const ValueKey('update-dialog')), findsNothing);
      await t.pump(const Duration(seconds: 6));
      state.dispose();
    });

    testWidgets('APK link fails to open → release page instead', (t) async {
      addTearDown(t.view.reset);
      updateClientFactory = () => _Client(_release());
      final opened = <String>[];
      updateUrlOpener = (u, m) async {
        opened.add('$u');
        if (u.path.endsWith('.apk')) throw StateError('no activity');
        return true;
      };
      fakeAbis = const ['arm64-v8a'];
      final state = await openDialog(t, 'en');
      await settleTap(t, find.byKey(const ValueKey('update-go')));
      expect(opened, ['$_dl/veilon-client-arm64-v8a.apk', _page]);
      expect(find.text(S('en').t('update.pageOpened')), findsOneWidget);
      await t.pump(const Duration(seconds: 6));
      state.dispose();
    });

    for (final lang in ['fa', 'en']) {
      testWidgets('no browser at all → clear error ($lang)', (t) async {
        addTearDown(t.view.reset);
        updateClientFactory = () => _Client(_release());
        final opened = <String>[];
        updateUrlOpener = (u, m) async {
          opened.add('$u');
          return false;
        };
        fakeAbis = const ['armeabi-v7a'];
        final state = await openDialog(t, lang);
        await settleTap(t, find.byKey(const ValueKey('update-go')));
        expect(opened, ['$_dl/veilon-client-armeabi-v7a.apk', _page]);
        expect(find.text(S(lang).t('update.err.openFailed')), findsOneWidget);
        await t.pump(const Duration(seconds: 6));
        state.dispose();
      });
    }

    for (final lang in ['fa', 'en']) {
      testWidgets('dialog fits at 320 dp ($lang)', (t) async {
        addTearDown(t.view.reset);
        updateClientFactory = () => _Client(_release());
        fakeAbis = const ['arm64-v8a'];
        final state = await openDialog(t, lang, width: 320);
        expect(find.byKey(const ValueKey('update-dialog')), findsOneWidget);
        expect(t.takeException(), isNull);
        final go = t.getRect(find.byKey(const ValueKey('update-go')));
        expect(go.left >= 0 && go.right <= 320, isTrue);
        await settleTap(t, find.text(S(lang).t('update.later')));
        await t.pump(const Duration(seconds: 6));
        state.dispose();
      });
    }
  });

  group('split tunneling without QUERY_ALL_PACKAGES', () {
    setUpAll(loadAppFonts);
    setUp(() {
      calls.clear();
      installNativeMocks();
    });
    tearDown(() => fakeApps = null);

    testWidgets('the app list comes from installedApps and selection still saves', (t) async {
      t.view.physicalSize = const Size(360 * 3, 780 * 3);
      t.view.devicePixelRatio = 3;
      addTearDown(t.view.reset);
      fakeApps = [
        {'package': 'org.telegram.messenger', 'label': 'Telegram', 'system': false, 'internet': true},
        {'package': 'com.android.chrome', 'label': 'Chrome', 'system': false, 'internet': true},
      ];
      SharedPreferences.setMockInitialValues({
        'flutter.profiles': jsonEncode([vlessReality()]),
        'flutter.settings': jsonEncode({'language': 'en'}),
        'flutter.selected': 'p-vless',
      });
      final state = AppState();
      await state.init();
      await t.pumpWidget(VeilonApp(state: state));
      await t.pump(const Duration(milliseconds: 500));
      Navigator.of(t.element(find.byType(Shell))).push(MaterialPageRoute(builder: (_) => const PerAppPage()));
      for (var i = 0; i < 20; i++) {
        await t.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 5)));
        await t.pump(const Duration(milliseconds: 50));
      }
      expect(calls.where((c) => c.method == 'installedApps'), hasLength(1));
      expect(find.text('Telegram'), findsOneWidget);
      expect(find.text('Chrome'), findsOneWidget);
      await t.tap(find.byKey(const ValueKey('perapp-mode-include')));
      await t.pump(const Duration(milliseconds: 300));
      await t.tap(find.text('Telegram'));
      await t.pump(const Duration(milliseconds: 300));
      expect(state.settings.perAppMode, 'include');
      expect(state.settings.perAppPackages, contains('org.telegram.messenger'));
      await t.pump(const Duration(seconds: 3));
      state.dispose();
    });
  });
}
