// v1.0.15: Mieru, ShadowQUIC and TrustTunnel (mihomo core).
// test/fixtures/v115_profiles.json is real ParseContent JSON from the 1.0.15
// core (TestDumpFixture115): a Clash body with mieru / shadowquic /
// trusttunnel (HTTP/3, pinned) / an unsupported mieru UDP entry / vless,
// plus a mierus:// link. Fake credentials, documentation IPs.
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:veilon/core/app_state.dart';
import 'package:veilon/core/models.dart';
import 'package:veilon/core/profile_schema.dart';
import 'package:veilon/l10n/strings.dart';
import 'package:veilon/main.dart';
import 'package:veilon/theme/palette.dart';
import 'package:veilon/ui/pages/home_page.dart';
import 'package:veilon/ui/pages/profile_editor_page.dart';
import 'package:veilon/ui/shell.dart';
import 'package:veilon/ui/widgets/proto_badge.dart';

import 'helpers.dart';

Map<String, dynamic> fixture() =>
    jsonDecode(File('test/fixtures/v115_profiles.json').readAsStringSync()) as Map<String, dynamic>;

List<Map<String, dynamic>> mihomoProfiles() => [
      for (final p in (fixture()['profiles'] as List).cast<Map<String, dynamic>>())
        if (const {'mieru', 'shadowquic', 'trusttunnel'}.contains(p['type'])) p,
    ];

final _live = <AppState>[];

Future<AppState> seeded(String lang, {String theme = 'dark'}) async {
  SharedPreferences.setMockInitialValues({
    'flutter.settings': jsonEncode({'language': lang, 'theme': theme}),
  });
  final s = AppState();
  await s.init();
  fakeParseText = jsonEncode(fixture());
  final r = await s.importText('pasted clash or links');
  expect(r.$1, 5, reason: 'all fixture profiles imported');
  final ids = {for (final p in s.profiles) p.name: p.id};
  s.pings.addAll({ids['M']!: 158, ids['S']!: 156, ids['T']!: 157});
  s.selectedId = ids['T'];
  _live.add(s);
  return s;
}

Future<void> done(WidgetTester t) async {
  await t.pumpWidget(const SizedBox());
  await t.pump(const Duration(seconds: 1));
  for (final s in _live) {
    s.dispose();
  }
  _live.clear();
  fakeParseText = null;
  Palette.use(darkPalette);
}

void phone(WidgetTester t, {double width = 360, double height = 780}) {
  t.view.physicalSize = Size(width * 3, height * 3);
  t.view.devicePixelRatio = 3;
}

Future<void> settle(WidgetTester t, [int frames = 12]) async {
  for (var i = 0; i < frames; i++) {
    await t.pump(const Duration(milliseconds: 100));
  }
}

Future<void> openServers(WidgetTester t, AppState state) async {
  await t.pumpWidget(VeilonApp(state: state));
  await settle(t);
  Shell.goTo(t.element(find.byType(TabRail)), 1);
  await settle(t);
}

bool hasZwnj(String s) => s.contains('\u200c');

void main() {
  setUpAll(loadAppFonts);
  setUp(installNativeMocks);
  tearDown(() => Palette.use(darkPalette));

  group('names and labels', () {
    test('protocol names', () {
      expect(Profile.protocolName('mieru'), 'Mieru');
      expect(Profile.protocolName('shadowquic'), 'ShadowQUIC');
      expect(Profile.protocolName('trusttunnel'), 'TrustTunnel');
    });
    test('row labels from the real core JSON', () {
      final by = {for (final p in mihomoProfiles()) p['name']: Profile.fromJson(p)};
      expect(by['M']!.label, 'Mieru · TCP · XChaCha20');
      expect(by['S']!.label, 'ShadowQUIC · QUIC · TLS');
      expect(by['T']!.label, 'TrustTunnel · HTTP/3 · TLS');
      final h2 = Profile.fromJson({...by['T']!.json, 'quic': false});
      expect(h2.label, 'TrustTunnel · HTTP/2 · TLS');
      for (final p in by.values) {
        expect(p.pingable, isTrue, reason: '${p.type} gets a ping');
        expect(p.category, ProfileCategory.xray);
      }
    });
    test('badges and core tag', () {
      expect(ProtoBadge.look('mieru').$1, 'MI');
      expect(ProtoBadge.look('shadowquic').$1, 'SQ');
      expect(ProtoBadge.look('trusttunnel').$1, 'TT');
      expect(CoreTag.label('mihomo'), 'mihomo');
    });
    test('old types unchanged', () {
      expect(Profile.fromJson(vlessReality()).label, 'VLESS · TCP · Reality');
      expect(ProtoBadge.look('vless').$1, 'VL');
      expect(Profile.protocolName('hysteria2'), 'Hysteria2');
    });
  });

  group('editor schema', () {
    test('groups and fields', () {
      for (final type in ['mieru', 'shadowquic', 'trusttunnel']) {
        expect(profileTypes, contains(type));
        expect(manualTypes, contains(type));
        final paths = [for (final g in groupsFor(type)) ...g.fields.map((f) => f.path)];
        expect(paths, containsAll(['name', 'server', 'port', 'username', 'password', 'noUdp']), reason: type);
        for (final g in groupsFor(type)) {
          for (final f in g.fields) {
            expect(hasZwnj(f.fa) || hasZwnj(f.hintFa) || hasZwnj(g.fa), isFalse, reason: '${f.path}: no ZWNJ');
          }
        }
      }
      final mieru = [for (final g in groupsFor('mieru')) ...g.fields.map((f) => f.path)];
      expect(mieru, containsAll(['multiplexing', 'ports']));
      final tt = [for (final g in groupsFor('trusttunnel')) ...g.fields.map((f) => f.path)];
      expect(tt, containsAll(['sni', 'quic', 'pinSHA256', 'insecure']));
      final sq = [for (final g in groupsFor('shadowquic')) ...g.fields.map((f) => f.path)];
      expect(sq, containsAll(['sni', 'alpn', 'congestion']));
    });

    test('validation', () {
      final tt = mihomoProfiles().firstWhere((p) => p['type'] == 'trusttunnel');
      final v = valuesOf(tt, 'trusttunnel');
      expect(validateAll(v), isEmpty);
      expect(v['quic'], 'true');
      expect(validateAll({...v, 'username': ''}).keys, contains('username'));
      expect(validateAll({...v, 'pinSHA256': 'abcd'})['pinSHA256']?.$1, 'pin');
      final m = valuesOf(mihomoProfiles().firstWhere((p) => p['type'] == 'mieru'), 'mieru');
      expect(validateAll(m), isEmpty);
      expect(validateAll({...m, 'ports': '30-20'})['ports']?.$1, 'portRange');
      expect(validateAll({...m, 'ports': '27001-27010'}), isEmpty);
      expect(editorErrors['pin'], isNotNull);
      expect(editorErrors['portRange'], isNotNull);
    });

    test('edit keeps the stored certificate and other keys', () {
      final tt = {...mihomoProfiles().firstWhere((p) => p['type'] == 'trusttunnel'), 'certDer': 'AAAA'};
      final v = valuesOf(tt, 'trusttunnel');
      final out = applyValues(tt, {...v, 'quic': 'false', 'name': 'Renamed'});
      expect(out['quic'], anyOf(isNull, false));
      expect(out['certDer'], 'AAAA');
      expect(out['name'], 'Renamed');
      expect(out['type'], 'trusttunnel');
      expect(connectionChanged(tt, out), isTrue);
    });
  });

  group('import', () {
    test('pasted text: all three types land, nothing else changes', () async {
      SharedPreferences.setMockInitialValues({'flutter.settings': jsonEncode({'language': 'fa'})});
      final a = AppState();
      await a.init();
      fakeParseText = jsonEncode(fixture());
      final r = await a.importText('x');
      expect(r.$1, 5);
      expect(a.profiles.map((p) => p.type).toSet(), {'mieru', 'shadowquic', 'trusttunnel', 'vless'});
      fakeParseText = null;
      a.dispose();
    });
    test('subscription: mihomo types are stored with the sub', () async {
      SharedPreferences.setMockInitialValues({'flutter.settings': jsonEncode({'language': 'fa'})});
      final a = AppState();
      await a.init();
      fakeSubResult = {'status': 200, 'title': 'Veilon', 'profiles': mihomoProfiles()};
      expect(await a.addSubscription('https://panel.example.com/sub/x'), isNull);
      expect(a.profiles.where((p) => p.subId == a.subs.single.id).map((p) => p.type).toSet(),
          {'mieru', 'shadowquic', 'trusttunnel'});
      fakeSubResult = null;
      a.dispose();
    });
  });

  group('servers page', () {
    for (final lang in ['fa', 'en']) {
      for (final theme in ['dark', 'light']) {
        testWidgets('cards $lang $theme', (t) async {
          phone(t);
          addTearDown(t.view.reset);
          final state = await seeded(lang, theme: theme);
          await openServers(t, state);
          expect(t.takeException(), isNull);
          expect(find.text('Mieru · TCP · XChaCha20'), findsNWidgets(2));
          expect(find.text('ShadowQUIC · QUIC · TLS'), findsOneWidget);
          expect(find.text('TrustTunnel · HTTP/3 · TLS'), findsOneWidget);
          await expectLater(goldenRoot(), matchesGoldenFile('goldens/v115_servers_${lang}_$theme.png'));
          await done(t);
        });
      }
    }

    testWidgets('home shows the mihomo core tag for the selected TrustTunnel', (t) async {
      phone(t);
      addTearDown(t.view.reset);
      final state = await seeded('fa');
      await t.pumpWidget(VeilonApp(state: state));
      await settle(t, 20);
      expect(find.text('mihomo'), findsWidgets);
      await expectLater(goldenRoot(), matchesGoldenFile('goldens/v115_home_fa_dark.png'));
      await done(t);
    });

    for (final lang in ['fa', 'en']) {
      testWidgets('editor for TrustTunnel ($lang)', (t) async {
        phone(t, height: 2400);
        addTearDown(t.view.reset);
        final state = await seeded(lang);
        final p = state.profiles.firstWhere((p) => p.type == 'trusttunnel');
        await t.pumpWidget(AppScope(
          state: state,
          child: SScope(
            s: S(lang),
            child: MaterialApp(
              debugShowCheckedModeBanner: false,
              theme: buildTheme(),
              builder: (c, child) => Directionality(textDirection: S(lang).dir, child: SScope(s: S(lang), child: child!)),
              home: ProfileEditorPage(profile: p),
            ),
          ),
        ));
        await settle(t);
        expect(t.takeException(), isNull);
        expect(find.text(lang == 'fa' ? 'پین گواهی (SHA-256)' : 'Certificate pin (SHA-256)'), findsWidgets);
        expect(find.text('HTTP/3 (QUIC)'), findsWidgets);
        await expectLater(goldenRoot(), matchesGoldenFile('goldens/v115_editor_tt_$lang.png'));
        await done(t);
      });
    }
  });
}
