import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:memoir/api.dart';
import 'package:memoir/main.dart';

void main() {
  const oldLink = 'https://example.com/#invite=abc%2B12%3D';
  const newLink = 'https://example.com/join/#invite=abc%2B12%3D';

  Future<void> openInvitation(WidgetTester tester, String link) async {
    await tester.binding.defaultBinaryMessenger.handlePlatformMessage(
      'memoir/invitation',
      const StandardMethodCodec().encodeMethodCall(MethodCall('open', link)),
      null,
    );
    await tester.pumpAndSettle();
  }

  testWidgets('从浏览器首次打开和再次打开都只预填邀请，仍能手动粘贴', (tester) async {
    await tester.pumpWidget(const MemoirApp(initialInvitation: newLink));
    await tester.pumpAndSettle();
    final field = find.byType(TextField);
    String contents() => tester.widget<TextField>(field).controller!.text;
    expect(find.text('已收到邀请'), findsOneWidget);
    expect(field, findsNothing);
    expect(readInvitation(newLink), (
      address: 'https://example.com',
      code: 'abc+12=',
    ));
    expect(find.text('开始聊天'), findsOneWidget);
    await tester.tap(find.text('换一个邀请'));
    await tester.pumpAndSettle();
    expect(contents(), isEmpty);
    await tester.tap(find.text('用试访码登录'));
    await tester.pumpAndSettle();
    expect(find.text('服务地址'), findsOneWidget);
    await openInvitation(tester, oldLink);
    expect(find.text('已收到邀请'), findsOneWidget);
    expect(find.text('开始聊天'), findsOneWidget);
    await tester.tap(find.text('换一个邀请'));
    await tester.pumpAndSettle();
    await tester.enterText(field, newLink);
    expect(contents(), newLink);
    await openInvitation(tester, oldLink);
    expect(find.text('已收到邀请'), findsOneWidget);
    expect(find.text('正在打开…'), findsNothing);
  });

  testWidgets('已登录时打开另一个邀请，不跳转、不切换账号也不清空正在写的消息', (tester) async {
    final api = MemoirApi(
      'https://example.com',
      'account',
      client: MockClient((req) async {
        expect(req.headers['Authorization'], 'Bearer account');
        final book = {'id': 1, 'title': '我的回忆录', 'draft': '', 'notes': ''};
        final response = req.url.path.endsWith('/1')
            ? {'book': book, 'entries': []}
            : {'book': book, 'ai': true, 'speech': false, 'call': false};
        return http.Response.bytes(utf8.encode(jsonEncode(response)), 200);
      }),
    );
    await tester.pumpWidget(MemoirApp(initialApi: api));
    await tester.pumpAndSettle();
    const message = '爸把蓝布包垫在我头底下。';
    await tester.enterText(find.byType(TextField), message);
    await tester.tap(find.byTooltip('更多'));
    await tester.pumpAndSettle();
    await openInvitation(tester, newLink);
    expect(find.byType(ListTile), findsNWidgets(2));
    expect(find.text('我的回忆录'), findsOneWidget);
    expect(find.text('退出登录'), findsOneWidget);
    expect(find.text('开始聊天'), findsNothing);
    await tester.binding.handlePopRoute();
    await tester.pumpAndSettle();
    expect(find.text(message), findsOneWidget);
  });
}
