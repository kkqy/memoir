import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:memoir/api.dart';
import 'package:memoir/main.dart';

void main() {
  testWidgets('前台跟随服务设置更新，保留当前书和输入，后台及退出后不续订', (tester) async {
    final queries = <String>[];
    final polls = <Completer<http.Response>>[];
    var loads = 0;
    final book = {'id': 7, 'title': '我的回忆录', 'notes': '', 'draft': ''};
    http.Response reply(Json data) =>
        http.Response.bytes(utf8.encode(jsonEncode(data)), 200);
    const off = {'ai': false, 'speech': false, 'call': false};
    const on = {'ai': true, 'speech': true, 'call': true};
    final api = MemoirApi(
      'https://example.com',
      'code',
      client: MockClient((req) async {
        switch (req.url.path) {
          case '/api/books':
            return reply({
              'books': [book],
              'watch_services': true,
              ...off,
            });
          case '/api/books/7':
            loads++;
            return reply({
              'book': book,
              'entries': [
                {
                  'id': 1,
                  'kind': 'text',
                  'body': '第一次去武汉。',
                  'excerpt': '第一次去武汉。',
                  'selected': true,
                },
              ],
            });
          case '/api/books/services':
            queries.add(req.url.query);
            final pending = Completer<http.Response>();
            polls.add(pending);
            return pending.future;
          default:
            throw StateError('意外请求 ${req.url}');
        }
      }),
    );
    final binding = tester.binding;
    binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    addTearDown(
      () => binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed),
    );
    await tester.pumpWidget(MemoirApp(initialApi: api));
    await tester.pumpAndSettle();
    expect(queries, ['ai=false&speech=false']);
    expect(find.text('只记录，不回话'), findsOneWidget);
    expect(find.byTooltip('语音输入'), findsNothing);
    const draft = '那年我刚进厂，';
    await tester.enterText(find.byType(TextField), draft);
    polls.last.complete(reply(on));
    await tester.pumpAndSettle();
    expect(queries.last, 'ai=true&speech=true');
    expect(find.text('AI 陪伴'), findsOneWidget);
    expect(find.byTooltip('语音输入'), findsOneWidget);
    expect(find.byTooltip('语音通话'), findsOneWidget);
    expect(find.text(draft), findsOneWidget);
    expect(tester.testTextInput.isVisible, isTrue);
    expect(loads, 1);

    binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    binding.handleAppLifecycleStateChanged(AppLifecycleState.paused);
    polls.last.complete(reply(on));
    await tester.pump(const Duration(seconds: 30));
    expect(queries, hasLength(2));
    binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pumpAndSettle();
    expect(queries, hasLength(3));
    polls.last.complete(http.Response('', 503));
    await tester.pump();
    await tester.pump(const Duration(seconds: 4));
    expect(queries, hasLength(3));
    expect(find.byType(SnackBar), findsNothing);
    await tester.pump(const Duration(seconds: 1));
    expect(queries, hasLength(4));
    polls.last.complete(reply(off));
    await tester.pumpAndSettle();
    expect(find.byTooltip('语音通话'), findsNothing);
    expect(find.byTooltip('语音输入'), findsNothing);
    expect(find.text(draft), findsOneWidget);
    expect(loads, 1);
    expect(queries, hasLength(5));

    await tester.tap(find.byTooltip('更多'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('我的回忆录'));
    await tester.pumpAndSettle();
    polls.last.complete(reply(on));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('书稿选项'));
    await tester.pumpAndSettle();
    expect(find.text('用已选素材写稿'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    polls.last.complete(reply(off));
    await tester.pump(const Duration(seconds: 30));
    expect(queries, hasLength(6));
  });
}
