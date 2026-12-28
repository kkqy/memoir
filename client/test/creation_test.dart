import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:memoir/api.dart';
import 'package:memoir/book.dart';
import 'package:memoir/main.dart';

void main() {
  testWidgets('选取部分原话，预览建议时不改动现稿，主动采用才保存', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    final book = <String, dynamic>{
      'id': 7,
      'title': '去武汉的那一夜',
      'notes': '',
      'draft': '我俩坐了一宿硬座。',
    };
    const original = '一九八四年，我去武汉念大学。后来我偷偷哭了。';
    const edited = '一九八四年，我去武汉念大学。';
    final entry = <String, dynamic>{
      'id': 42,
      'kind': 'voice',
      'body': original,
      'excerpt': original,
      'selected': false,
    };
    const instruction = '保留“一宿”这个说法。';
    int saves = 0;
    final requests = <String>[];
    final client = MockClient((req) async {
      expect(req.headers['Authorization'], 'Bearer test-code');
      Json response;
      switch ((req.method, req.url.path)) {
        case ('GET', '/api/books'):
          response = {
            'book': {...book, 'entries': 1},
            'ai': true,
            'speech': true,
            'call': true,
          };
        case ('GET', '/api/books/7'):
          response = {
            'book': book,
            'entries': [
              entry,
              {
                'id': 43,
                'kind': 'question',
                'body': '那趟车上，您最先想起什么？',
                'selected': false,
              },
            ],
          };
        case ('PATCH', '/api/books/7/entries/42'):
          entry.addAll(jsonDecode(utf8.decode(req.bodyBytes)) as Json);
          return http.Response('', 204);
        case ('PUT', '/api/books/7/entries/42/transcript'):
          entry['original'] = original;
          entry['body'] =
              (jsonDecode(utf8.decode(req.bodyBytes)) as Json)['text'];
          response = entry;
        case ('POST', '/api/books/7/suggest/revision'):
          expect(jsonDecode(utf8.decode(req.bodyBytes)), {
            'instruction': instruction,
          });
          requests.add('修订');
          response = {'text': '一九八四年，我去武汉念大学。我俩坐了一宿硬座。'};
        case ('POST', '/api/books/7/suggest/draft'):
          expect(req.bodyBytes, isEmpty);
          requests.add('新稿');
          response = {'text': '我俩在火车上坐了一夜。'};
        case ('PATCH', '/api/books/7'):
          saves++;
          book.addAll(jsonDecode(utf8.decode(req.bodyBytes)) as Json);
          response = book;
        default:
          throw StateError('意外的请求 ${req.url}');
      }
      return http.Response.bytes(utf8.encode(jsonEncode(response)), 200);
    });
    final api = MemoirApi(
      'https://memoir.example.com/',
      'test-code',
      client: client,
    );
    await tester.pumpWidget(MemoirApp(initialApi: api));
    await tester.pumpAndSettle();
    Future<void> tap(String label) async {
      final target = find.text(label);
      await tester.ensureVisible(target);
      await tester.pumpAndSettle();
      await tester.tap(target);
      await tester.pumpAndSettle();
    }

    expect(find.text('阿禾'), findsOneWidget);
    expect(find.text('摘录原话'), findsNothing);
    await tester.longPress(find.text(original));
    await tester.pumpAndSettle();
    await tap('摘录原话');
    await tester.enterText(find.byType(TextField).last, edited);
    await tap('选入');
    expect(entry['body'], original);
    expect(entry['excerpt'], edited);
    expect(entry['selected'], isTrue);
    await tester.longPress(find.text(original));
    await tester.pumpAndSettle();
    await tap('校对转写');
    const corrected = '一九八四年九月，我去武汉念大学。后来我偷偷哭了。';
    await tester.enterText(find.byType(TextField).last, corrected);
    await tap('最初转写');
    expect(find.text(original), findsOneWidget);
    await tap('校对稿');
    expect(find.text(corrected), findsOneWidget);
    await tap('保存');
    expect(find.text(corrected), findsOneWidget);
    expect(entry['excerpt'], edited);
    await tester.longPress(find.text(corrected));
    await tester.pumpAndSettle();
    await tap('校对转写');
    await tap('最初转写');
    expect(find.text(original), findsOneWidget);
    await tester.tap(find.byTooltip('取消'));
    await tester.pumpAndSettle();
    tester.view.physicalSize = const Size(320, 568);
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    addTearDown(tester.view.resetViewInsets);
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('更多'));
    await tester.pumpAndSettle();
    await tap('我的回忆录');
    await tester.tap(find.byTooltip('书稿选项'));
    await tester.pumpAndSettle();
    await tap('用已选素材写稿');
    expect(requests, isEmpty);
    await tester.enterText(find.byType(TextFormField), instruction);
    await tap('重新拟写');
    expect(find.byType(TextFormField), findsNothing);
    await tap('生成建议稿');
    expect(requests, ['新稿']);
    await tester.tap(find.byTooltip('取消'));
    await tester.pumpAndSettle();
    expect(saves, 0);
    await tester.tap(find.byTooltip('书稿选项'));
    await tester.pumpAndSettle();
    await tap('用已选素材写稿');
    await tap('修订现稿');
    final input = find.byType(TextFormField);
    await tester.enterText(input, '  $instruction  ');
    tester.view.viewInsets = const FakeViewPadding(bottom: 280);
    await tester.pumpAndSettle();
    expect(input.hitTestable(), findsOneWidget);
    expect(tester.getBottomRight(input).dy, lessThanOrEqualTo(288));
    await tester.tap(find.text('生成建议稿'));
    tester.view.resetViewInsets();
    await tester.pumpAndSettle();
    expect(requests, ['新稿', '修订']);
    await tap('核对素材');
    expect(find.text('讲述摘录'), findsOneWidget);
    expect(find.text(edited), findsOneWidget);
    expect(find.textContaining('偷偷哭了'), findsNothing);
    await tap('收起');
    await tap('当前稿');
    expect(find.text('我俩坐了一宿硬座。'), findsOneWidget);
    expect(saves, 0);
    await tap('建议稿');
    await tester.enterText(find.byType(TextField).last, '我俩在火车上坐了一宿。');
    await tap('采用并保存');
    expect(saves, 1);
    expect(book['draft'], '我俩在火车上坐了一宿。');
    expect(find.text('我俩在火车上坐了一宿。'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('只排版时先看封面，取消不保存，换封面不改原文', (tester) async {
    tester.view.physicalSize = const Size(320, 568);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    const draft = '家门口有条河。\n\n我爸把蓝布包垫在我头底下。';
    final book = {'id': 5, 'title': '河风吹过蓝布包', 'draft': draft, 'notes': ''};
    var saves = 0;
    final api = MemoirApi(
      'https://memoir.example.com',
      'code',
      client: MockClient((req) async {
        Json response;
        switch ((req.method, req.url.path)) {
          case ('GET', '/api/books/5'):
            response = {'book': book, 'can_layout': true, 'entries': []};
          case ('POST', '/api/books/5/suggest/memoir-revision'):
            expect(jsonDecode(utf8.decode(req.bodyBytes)), {
              'instruction': '只排版',
            });
            response = {
              'text': draft,
              'cover': '远山',
              'placement': '有 1 张照片会放在对应的故事旁。',
            };
          case ('PATCH', '/api/books/5'):
            saves++;
            expect(jsonDecode(utf8.decode(req.bodyBytes)), {
              'draft': draft,
              'cover': '水岸',
            });
            response = book;
          default:
            throw StateError('意外的请求 ${req.url}');
        }
        return http.Response.bytes(utf8.encode(jsonEncode(response)), 200);
      }),
    );
    addTearDown(api.close);
    await tester.pumpWidget(
      MaterialApp(
        home: BookPage(api: api, id: 5, ai: true, speech: false, call: false),
      ),
    );
    await tester.pumpAndSettle();
    Future<void> tap(String label) async {
      final target = find.text(label);
      await tester.ensureVisible(target);
      await tester.pumpAndSettle();
      await tester.tap(target);
      await tester.pumpAndSettle();
    }

    await tester.tap(find.byTooltip('更多'));
    await tester.pumpAndSettle();
    await tap('我的回忆录');
    for (final confirm in [false, true]) {
      await tap('更新书稿');
      await tap('只排版');
      expect(find.byType(TextFormField), findsNothing);
      await tap('看看排版建议');
      expect(find.textContaining('阿禾推荐「远山」'), findsOneWidget);
      await tap('水岸');
      expect(saves, 0);
      await tap(confirm ? '采用并保存' : '取消');
    }
    expect(saves, 1);
    expect(find.text(draft), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('没有 AI 也能用原话成稿，排除待确认内容、私话、图注和提问', (tester) async {
    final book = <String, dynamic>{
      'id': 9,
      'title': '那趟车',
      'draft': '我改过的句子。',
      'notes': '',
    };
    const first = '我俩坐了一宿硬座。';
    const second = '爸把蓝布包垫在我头底下。';
    final requests = <String>[];
    final api = MemoirApi(
      'https://memoir.example.com',
      'code',
      client: MockClient((req) async {
        requests.add('${req.method} ${req.url.path}');
        if (req.method == 'PATCH') {
          book.addAll(jsonDecode(utf8.decode(req.bodyBytes)) as Json);
          return http.Response.bytes(utf8.encode(jsonEncode(book)), 200);
        }
        final entries = [
          for (final (id, kind, excerpt, selected) in const [
            (9, 'text', '后来已经改正过的旧说法', true),
            (10, 'voice', '还没有想清的年份', true),
            (11, 'voice', first, true),
            (12, 'photo', '我爸的照片', true),
            (13, 'text', '不想说的事', false),
            (14, 'question', '当时是在哪里？', false),
            (15, 'text', '  ', true),
            (16, 'text', second, true),
          ])
            {
              'id': id,
              'kind': kind,
              'excerpt': excerpt,
              'selected': selected,
              if (id == 9) 'eligible': false,
              'body': '这句私话不写进书。',
            },
        ];
        return http.Response.bytes(
          utf8.encode(
            jsonEncode({
              'book': book,
              'entries': entries,
              'memories': [
                {
                  'id': 10,
                  'source': 10,
                  'text': '还没有想清的年份',
                  'state': 'pending',
                },
              ],
            }),
          ),
          200,
        );
      }),
    );
    addTearDown(api.close);
    await tester.pumpWidget(
      MaterialApp(
        home: BookPage(api: api, id: 9, ai: false, speech: false, call: false),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('只记录，不回话'), findsOneWidget);
    expect(find.textContaining('今天过得'), findsNothing);
    await tester.tap(find.byTooltip('更多'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('我的回忆录'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('书稿选项'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('用原话成稿'));
    await tester.pumpAndSettle();
    expect(
      tester.widget<TextField>(find.byType(TextField)).controller!.text,
      '$first\n\n$second',
    );
    expect(requests, ['GET /api/books/9']);
    await tester.tap(find.text('当前稿'));
    await tester.pumpAndSettle();
    expect(find.text(book['draft']), findsOneWidget);
    await tester.tap(find.text('建议稿'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('采用并保存'));
    await tester.pumpAndSettle();
    expect(requests, ['GET /api/books/9', 'PATCH /api/books/9']);
    expect(book['draft'], '$first\n\n$second');
  });

  test('粘贴邀请链接时分开地址和编码后的试访码', () {
    expect(readInvitation(' https://example.com:8443/#invite=abc%2B12%3D '), (
      address: 'https://example.com:8443',
      code: 'abc+12=',
    ));
    expect(() => readInvitation('没有邀请链接'), throwsA(isA<RequestError>()));
  });

  testWidgets('第一次进入直接聊天，发出的消息先出现，收到回复后没有重复', (tester) async {
    tester.view.physicalSize = const Size(320, 568);
    tester.view.devicePixelRatio = 1;
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    tester.view.padding = const FakeViewPadding(top: 24);
    addTearDown(tester.view.resetPadding);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    addTearDown(tester.view.resetViewInsets);
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    final entries = <Json>[];
    final book = {'id': 5, 'title': '我的回忆录', 'notes': '', 'draft': ''};
    final waiting = Completer<void>();
    Json? exclude;
    const body = '我第一次离家是去武汉读书。';
    const reply = '那时候，是谁送您去的？';
    final api = MemoirApi(
      'https://memoir.example.com',
      'code',
      client: MockClient((req) async {
        Json response;
        switch ((req.method, req.url.path)) {
          case ('GET', '/api/books'):
            response = {'book': book, 'ai': true, 'speech': true, 'call': true};
          case ('GET', '/api/books/5'):
            response = {'book': book, 'entries': entries};
          case ('POST', '/api/books/5/entries'):
            final text = jsonDecode(utf8.decode(req.bodyBytes))['body'];
            await waiting.future;
            entries.add({
              'id': 1,
              'kind': 'text',
              'body': text,
              'excerpt': text,
              'selected': false,
            });
            entries.add({
              'id': 2,
              'kind': 'question',
              'body': reply,
              'selected': false,
            });
            response = {'id': 1};
          case ('PATCH', '/api/books/5/entries/1'):
            exclude = jsonDecode(utf8.decode(req.bodyBytes)) as Json;
            entries.first['eligible'] = false;
            return http.Response('', 204);
          default:
            throw StateError('意外的请求 ${req.url}');
        }
        return http.Response.bytes(utf8.encode(jsonEncode(response)), 200);
      }),
    );
    await tester.pumpWidget(MemoirApp(initialApi: api));
    await tester.pumpAndSettle();
    expect(find.text('AI 陪伴'), findsOneWidget);
    expect(find.textContaining('今天过得'), findsOneWidget);
    expect(find.text('我的回忆录'), findsNothing);
    expect(find.byTooltip('语音通话'), findsOneWidget);
    expect(find.byTooltip('语音输入'), findsOneWidget);
    expect(find.byTooltip('添加照片'), findsOneWidget);
    await tester.enterText(find.byType(TextField), body);
    tester.view.viewInsets = const FakeViewPadding(bottom: 280);
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('发送'));
    tester.view.resetViewInsets();
    await tester.pumpAndSettle();
    expect(find.text(body), findsOneWidget);
    expect(find.text('正在输入…'), findsOneWidget);
    waiting.complete();
    await tester.pumpAndSettle();
    expect(find.text('正在输入…'), findsNothing);
    expect(find.text(body), findsOneWidget);
    expect(find.text(reply), findsOneWidget);
    await tester.ensureVisible(find.text(body));
    await tester.pumpAndSettle();
    await tester.longPress(find.text(body));
    await tester.pumpAndSettle();
    await tester.tap(find.text('这段不写进书'));
    await tester.pumpAndSettle();
    expect(exclude, {'selected': false});
    expect(find.text(body), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
  testWidgets('不手选素材也能改正往事、排除不想写的事，按本人意愿修订成书', (tester) async {
    final book = <String, dynamic>{
      'id': 7,
      'title': '我的回忆录',
      'draft': '',
      'notes': '',
    };
    const original = '我一九八五年去武汉上学。';
    const corrected = '我一九八四年去武汉上学。';
    const omit = '那天我哭了。';
    const request = '沿用原来的说法';
    final memories = <Json>[
      {'id': 1, 'state': 'pending', 'source': 3, 'text': original},
      {'id': 2, 'state': 'recorded', 'source': 4, 'text': omit},
    ];
    final changes = <Json>[];
    final api = MemoirApi(
      'https://memoir.example.com',
      'code',
      client: MockClient((req) async {
        Json response;
        switch ((req.method, req.url.path)) {
          case ('GET', '/api/books/7'):
            response = {'book': book, 'memories': memories, 'entries': []};
          case ('PUT', '/api/books/7/memories/1'):
            final change = jsonDecode(utf8.decode(req.bodyBytes)) as Json;
            changes.add(change);
            memories.first['text'] = change['text'];
            memories.first['state'] = 'confirmed';
            return http.Response('', 204);
          case ('PUT', '/api/books/7/memories/2'):
            changes.add(jsonDecode(utf8.decode(req.bodyBytes)) as Json);
            memories.removeLast();
            return http.Response('', 204);
          case ('POST', '/api/books/7/suggest/memoir'):
            expect(req.bodyBytes, isEmpty);
            response = {'text': corrected};
          case ('PATCH', '/api/books/7'):
            book.addAll(jsonDecode(utf8.decode(req.bodyBytes)) as Json);
            response = book;
          case ('POST', '/api/books/7/suggest/memoir-revision'):
            expect(jsonDecode(utf8.decode(req.bodyBytes)), {
              'instruction': request,
            });
            response = {'text': '准备修订的新句子。'};
          default:
            throw StateError('意外的请求 ${req.url}');
        }
        return http.Response.bytes(utf8.encode(jsonEncode(response)), 200);
      }),
    );
    addTearDown(api.close);
    await tester.pumpWidget(
      MaterialApp(
        home: BookPage(api: api, id: 7, ai: true, speech: false, call: false),
      ),
    );
    await tester.pumpAndSettle();
    Future<void> tap(String value) async {
      final target = find.text(value);
      await tester.ensureVisible(target);
      await tester.pumpAndSettle();
      await tester.tap(target);
      await tester.pumpAndSettle();
    }

    await tester.tap(find.byTooltip('更多'));
    await tester.pumpAndSettle();
    await tap('我的回忆录');
    await tap('记下的往事');
    expect(find.textContaining('暂不写进书'), findsOneWidget);
    await tap(original);
    expect(find.text('确实是这样'), findsOneWidget);
    await tap('改一改');
    await tester.enterText(find.byType(TextField), corrected);
    await tap('保存');
    expect(find.text(corrected), findsOneWidget);
    expect(find.textContaining('暂不写进书'), findsNothing);
    await tap(omit);
    await tap('这件事不写进书');
    expect(find.text(omit), findsNothing);
    expect(changes, [
      {'action': 'correct', 'text': corrected},
      {'action': 'exclude'},
    ]);
    await tester.pageBack();
    await tester.pumpAndSettle();
    await tap('整理成书');
    expect(find.text(corrected), findsOneWidget);
    expect(book['draft'], isEmpty);
    await tap('采用并保存');
    expect(book['draft'], corrected);
    await tap('更新书稿');
    expect(find.textContaining('当前正文和记下的往事'), findsOneWidget);
    await tester.enterText(find.byType(TextFormField), request);
    await tap('生成建议稿');
    expect(find.text('准备修订的新句子。'), findsOneWidget);
    const manual = '我自己写下的开头。';
    await tester.enterText(find.byType(TextField), manual);
    await tap('核对往事');
    await tap(corrected);
    await tap('改一改');
    await tester.enterText(find.byType(TextField), '一九八四年秋天，我去武汉上学。');
    await tap('保存');
    await tester.pageBack();
    await tester.pumpAndSettle();
    expect(find.text(manual), findsOneWidget);
    expect(find.textContaining('正文不会自动改'), findsOneWidget);
    await tester.tap(find.byTooltip('取消'));
    await tester.pumpAndSettle();
    expect(book['draft'], corrected);
    expect(find.textContaining('已保存的书稿不会自动改'), findsOneWidget);
  });
}
