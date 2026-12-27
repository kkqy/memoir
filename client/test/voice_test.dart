import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:memoir/api.dart';
import 'package:memoir/voice.dart';

class _Call extends MemoirApi {
  _Call() : super('https://memoir.example.com', 'demo');
  final socket = _Socket();

  @override
  Future<WebSocket> voice(int id, {required bool call}) async => socket;
}

class _Socket extends Stream<dynamic> implements WebSocket {
  final events = StreamController<dynamic>();
  final sent = <dynamic>[];
  @override
  int get readyState => WebSocket.open;
  @override
  void add(dynamic data) => sent.add(data);
  @override
  StreamSubscription<dynamic> listen(
    void Function(dynamic)? onData, {
    Function? onError,
    void Function()? onDone,
    bool? cancelOnError,
  }) => events.stream.listen(
    onData,
    onError: onError,
    onDone: onDone,
    cancelOnError: cancelOnError,
  );
  @override
  Future<void> close([int? code, String? reason]) => events.close();
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  late String mic;
  Future<_Socket> startCall(WidgetTester tester) async {
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(
      const MethodChannel('com.llfbandit.record/messages'),
      (call) async {
        if (call.method == 'create') {
          final id = call.arguments['recorderId'];
          mic = 'com.llfbandit.record/eventsRecord/$id';
          for (final name in ['com.llfbandit.record/events/$id', mic]) {
            messenger.setMockMethodCallHandler(
              MethodChannel(name),
              (call) async => null,
            );
          }
        }
        if (call.method == 'hasPermission') return true;
        return null;
      },
    );
    final api = _Call();
    addTearDown(api.close);
    await tester.pumpWidget(const MaterialApp(home: Text('访谈')));
    unawaited(
      Navigator.of(tester.element(find.text('访谈'))).push<String>(
        MaterialPageRoute(
          fullscreenDialog: true,
          builder: (_) => VoicePage(api: api, id: 7, call: true, title: '武汉往事'),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('接通'));
    api.socket.events.add('{"type":"ready"}');
    await tester.pumpAndSettle();
    expect(find.text('我在听'), findsOneWidget);
    return api.socket;
  }

  testWidgets('通话中返回也会提交最后一句，收到结束消息后再离页', (tester) async {
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('memoir/playback'),
      (call) async => null,
    );
    final socket = await startCall(tester);
    socket.events.add('{"type":"partial","text":"最后一"}');
    await tester.pumpAndSettle();
    await tester.binding.handlePopRoute();
    await tester.pumpAndSettle();
    expect(find.text('正在整理最后一句…'), findsOneWidget);
    await tester.tap(find.byType(CloseButton));
    await tester.runAsync(() async {});
    await tester.pumpAndSettle();
    expect(jsonDecode(socket.sent.single), {'type': 'finish'});
    socket.events.add('{"type":"transcript","text":"最后一句","turn":42}');
    socket.events.add('{"type":"ended"}');
    await tester.pumpAndSettle();
    expect(find.text('访谈'), findsOneWidget);
  });

  testWidgets('插话后忽略迟到的播放完成信号，只有完整播完的新问题发送回执', (tester) async {
    final messenger = tester.binding.defaultBinaryMessenger;
    final first = Completer<bool>();
    int drainCount = 0, flushCount = 0;
    messenger.setMockMethodCallHandler(const MethodChannel('memoir/playback'), (
      call,
    ) async {
      if (call.method == 'flush') flushCount++;
      if (call.method == 'drain') {
        drainCount++;
        if (drainCount == 1) return first.future;
        return true;
      }
      return null;
    });
    final socket = await startCall(tester);

    Future<void> question(int turn) async {
      socket.events.add('{"type":"question","turn":$turn,"text":"问题$turn"}');
      socket.events.add(Uint8List.fromList([1, 0]));
      socket.events.add('{"type":"audio_end","turn":$turn}');
      await tester.pumpAndSettle();
    }

    await question(1);
    expect(drainCount, 1);
    await messenger.handlePlatformMessage(
      mic,
      const StandardMethodCodec().encodeSuccessEnvelope(
        Uint8List.fromList([3, 0]),
      ),
      null,
    );
    socket.events.add('{"type":"speaking"}');
    await tester.pumpAndSettle();
    expect(flushCount, 1);
    expect(find.text('问题1'), findsNothing);
    first.complete(true);
    await tester.pumpAndSettle();
    expect(socket.sent.single, [3, 0]);
    await question(2);
    expect(jsonDecode(socket.sent.last), {'type': 'played', 'turn': 2});
    await tester.tap(find.text('结束通话'));
    await tester.pumpAndSettle();
    // 让录音插件取消原生事件订阅的异步回调返回，再检查收尾消息。
    await tester.runAsync(() async {});
    await tester.pumpAndSettle();
    expect(jsonDecode(socket.sent.last), {'type': 'finish'});
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pumpAndSettle();
  });
}
