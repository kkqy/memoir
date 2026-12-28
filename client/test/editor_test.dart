import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:memoir/editor.dart';
import 'package:memoir/style.dart';

void main() {
  testWidgets('小屏大字下，显示键盘后能修改建议稿，对照现稿后保留手改', (tester) async {
    tester.view.physicalSize = const Size(320, 568);
    tester.view.devicePixelRatio = 1;
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    tester.view.padding = const FakeViewPadding(top: 24);
    addTearDown(tester.view.resetPadding);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    addTearDown(tester.view.resetViewInsets);
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    String? saved;
    await tester.pumpWidget(
      MaterialApp(
        theme: memoirTheme(Brightness.light),
        home: Editor(
          title: '书稿',
          hint: '请对照当前稿，看看改过的说法还在不在。采用后会替换现稿。',
          original: '我俩坐了一宿硬座。',
          suggestion: '那趟车上，我俩坐了一夜。',
          action: '采用并保存',
          viewSources: () async => null,
          save: (text) async => saved = text,
        ),
      ),
    );
    await tester.pumpAndSettle();
    final field = find.byType(TextField);
    await tester.tap(field);
    tester.view.viewInsets = const FakeViewPadding(bottom: 280);
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(tester.getSize(field).height, greaterThan(130));
    const updated = '那趟车上，我俩坐了一宿。';
    await tester.enterText(field, updated);
    await tester.tap(find.text('当前稿'));
    tester.view.resetViewInsets();
    await tester.pumpAndSettle();
    expect(find.text('我俩坐了一宿硬座。'), findsOneWidget);
    expect(saved, isNull);
    await tester.tap(find.text('建议稿'));
    await tester.pumpAndSettle();
    expect(find.text(updated), findsOneWidget);
    await tester.tap(find.text('采用并保存'));
    await tester.pumpAndSettle();
    expect(saved, updated);
  });

  testWidgets('窄屏大字下能查看并修改书名', (tester) async {
    tester.view.physicalSize = const Size(320, 568);
    tester.view.devicePixelRatio = 1;
    tester.platformDispatcher.textScaleFactorTestValue = 1.8;
    tester.view.viewInsets = const FakeViewPadding(bottom: 280);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    addTearDown(tester.view.resetViewInsets);
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    String? title;
    await tester.pumpWidget(
      MaterialApp(
        theme: memoirTheme(Brightness.light),
        home: Builder(
          builder: (ctx) => Scaffold(
            body: TextButton(
              onPressed: () async =>
                  title = await editTitle(ctx, current: '我的往事'),
              child: const Text('书名'),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('书名'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(find.text('我的往事'), findsOneWidget);
    await tester.enterText(find.byType(TextFormField), '一九八四');
    await tester.tap(find.text('保存'));
    await tester.pumpAndSettle();
    expect(title, '一九八四');
  });
}
