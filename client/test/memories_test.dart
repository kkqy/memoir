import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:memoir/api.dart';
import 'package:memoir/manuscript.dart';
import 'package:memoir/style.dart';

void main() {
  testWidgets('一件事只显示一段，展开后可移出其中一句，大字下仍能核对其余原话', (tester) async {
    tester.view.physicalSize = const Size(320, 568);
    tester.view.devicePixelRatio = 1;
    tester.platformDispatcher.textScaleFactorTestValue = 1.8;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    const first = '我原来在纺织厂上班。';
    const second = '那会儿我看三台织布机。';
    const combined = '在纺织厂的日子里，我一个人看三台织布机。';
    const earlier = '小时候，我在村里念书。';
    const pending = '我还没出生就上学了。';
    bool removed = false;
    Json response() => {
      'document': [
        {
          'id': 3,
          'text': earlier,
          'sources': [3],
        },
        if (!removed)
          {
            'id': 1,
            'text': combined,
            'sources': [1, 2],
          },
      ],
      'memories': [
        {'id': 3, 'source': 3, 'text': earlier, 'state': 'confirmed'},
        {'id': 1, 'source': 1, 'text': first, 'state': 'recorded'},
        if (!removed)
          {'id': 2, 'source': 2, 'text': second, 'state': 'recorded'},
        {'id': 4, 'source': 4, 'text': pending, 'state': 'pending'},
      ],
    };
    final api = MemoirApi(
      'https://memoir.example.com',
      'demo',
      client: MockClient((req) async {
        if (req.method == 'PUT') {
          expect(req.url.path, '/api/books/7/memories/2');
          expect(jsonDecode(utf8.decode(req.bodyBytes)), {'action': 'exclude'});
          removed = true;
          return http.Response('', 204);
        }
        expect(req.url.path, '/api/books/7');
        return http.Response.bytes(utf8.encode(jsonEncode(response())), 200);
      }),
    );
    await tester.pumpWidget(
      MaterialApp(
        theme: memoirTheme(Brightness.light),
        home: Memories(
          api: api,
          path: '/7',
          items: readMemories(response()),
          refreshed: (_) {},
        ),
      ),
    );
    await tester.pumpAndSettle();
    Future<void> tap(String label) async {
      await tester.ensureVisible(find.text(label));
      await tester.pumpAndSettle();
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }

    expect(find.text(combined), findsOneWidget);
    expect(find.text(first), findsNothing);
    expect(find.text(second), findsNothing);
    await tap('查看 2 条原话');
    expect(find.text(first), findsOneWidget);
    await tap(second);
    await tap('这件事不写进书');
    expect(removed, isTrue);
    expect(find.text(combined), findsNothing);
    expect(find.text(first), findsOneWidget);
    expect(find.text(second), findsNothing);
    expect(find.text(pending), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
