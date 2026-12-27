import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:record/record.dart';

import 'api.dart';
import 'style.dart';

class VoicePage extends StatefulWidget {
  const VoicePage({
    super.key,
    required this.api,
    required this.id,
    required this.call,
    required this.title,
  });
  final MemoirApi api;
  final int id;
  final bool call;
  final String title;

  @override
  State<VoicePage> createState() => _VoicePageState();
}

enum _Phase { idle, connecting, listening, finishing, ended }

class _VoicePageState extends State<VoicePage> with WidgetsBindingObserver {
  static const output = MethodChannel('memoir/playback');
  final recorder = AudioRecorder();
  WebSocket? socket;
  _Phase phase = _Phase.idle;
  String label = '';
  String partial = '';
  String transcript = '';
  String question = '';
  String? error;
  int? playing;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.paused) {
      if (phase == _Phase.listening) _finish();
      if (phase == _Phase.connecting) _fail('已取消连接。');
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    phase = _Phase.ended;
    socket?.close();
    recorder.dispose();
    if (widget.call) output.invokeMethod<void>('flush');
    super.dispose();
  }

  void _fail(String message) {
    if (!mounted || phase == _Phase.ended) return;
    setState(() {
      phase = _Phase.ended;
      error = message;
    });
    socket?.close();
    recorder.cancel();
    if (widget.call) output.invokeMethod<void>('flush');
  }

  Future<void> _play(Uint8List data) async {
    try {
      await output.invokeMethod<void>('play', data);
    } on PlatformException {
      _fail('播放没有成功，已保存的话可以在聊天里查看。');
    }
  }

  // 等待手机播完的同时，保持接收通话事件，以便讲述者随时插话。
  Future<void> _acknowledge(int turn) async {
    try {
      final complete = await output.invokeMethod<bool>('drain');
      if (mounted &&
          complete == true &&
          phase == _Phase.listening &&
          turn == playing) {
        socket?.add(jsonEncode({'type': 'played', 'turn': turn}));
        setState(() => label = '我在听');
      }
    } on PlatformException {
      _fail('未能完成播放，请稍后再试。');
    }
  }

  Future<void> _start() async {
    setState(() => phase = _Phase.connecting);
    try {
      if (!await recorder.hasPermission()) {
        _fail('需要允许使用麦克风，才能听到你的讲述。');
        return;
      }
      if (!mounted || phase != _Phase.connecting) return;
      final connection = await widget.api.voice(widget.id, call: widget.call);
      if (!mounted || phase != _Phase.connecting) {
        await connection.close();
        return;
      }
      socket = connection;
      await for (final data in connection) {
        if (!mounted || phase == _Phase.ended) return;
        if (data is Uint8List) {
          if (phase == _Phase.listening && playing != null) {
            unawaited(_play(data));
          }
          continue;
        }
        final event = jsonDecode(data as String) as Json;
        final text = event['text'] as String? ?? '';
        switch (event['type']) {
          case 'ready':
            final audio = await recorder.startStream(
              RecordConfig(
                encoder: AudioEncoder.pcm16bits,
                sampleRate: 16000,
                numChannels: 1,
                echoCancel: widget.call,
                noiseSuppress: true,
                streamBufferSize: 3200,
                androidConfig: widget.call
                    ? const AndroidRecordConfig(
                        audioSource: AndroidAudioSource.voiceCommunication,
                        audioManagerMode: AudioManagerMode.modeInCommunication,
                        speakerphone: true,
                        manageBluetooth: false,
                      )
                    : const AndroidRecordConfig(manageBluetooth: false),
              ),
            );
            if (!mounted || phase != _Phase.connecting) return;
            audio.listen((chunk) {
              if (socket?.readyState == WebSocket.open) connection.add(chunk);
            }, onError: (Object _) => _fail('麦克风暂时不可用。'));
            setState(() {
              phase = _Phase.listening;
              label = widget.call ? '我在听' : '正在听写';
            });
          case 'speaking':
            playing = null;
            await output.invokeMethod<void>('flush');
            if (!mounted) return;
            setState(() {
              label = '我在听';
              question = '';
              partial = '';
            });
          case 'partial':
            setState(() => partial = text);
          case 'transcript':
            setState(() {
              transcript = widget.call ? text : transcript + text;
              partial = '';
              label = '正在想下一句…';
            });
          case 'question':
            if (phase != _Phase.listening) continue;
            setState(() {
              playing = event['turn'];
              question = text;
              label = '阿禾在说';
            });
          case 'audio_end':
            if (playing == event['turn']) {
              unawaited(_acknowledge(event['turn']));
            }
          case 'notice':
            await output.invokeMethod<void>('flush');
            if (mounted) {
              setState(() {
                label = '我在听';
                question = text;
              });
            }
          case 'ended':
            if (!widget.call && transcript.isEmpty) {
              _fail('没有听清，请再说一次。');
              return;
            }
            phase = _Phase.ended;
            Navigator.pop(context, widget.call ? null : transcript);
            return;
          case 'error':
            _fail(text);
            return;
        }
      }
      _fail('连接已断开，请回到聊天里看看。');
    } on PlatformException {
      _fail('手机暂时无法使用语音，请检查麦克风权限。');
    } catch (e) {
      _fail(messageFor(e));
    }
  }

  Future<void> _finish() async {
    if (phase != _Phase.listening) return;
    setState(() {
      phase = _Phase.finishing;
      playing = null;
    });
    if (widget.call) await output.invokeMethod<void>('flush');
    await recorder.stop();
    if (mounted && socket?.readyState == WebSocket.open) {
      socket!.add(jsonEncode({'type': 'finish'}));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final call = widget.call;
    final active = phase == _Phase.listening;
    final status = switch (phase) {
      _Phase.idle => call ? '和阿禾聊一聊' : '想说什么就说吧',
      _Phase.connecting => '正在连接…',
      _Phase.listening => label,
      _Phase.finishing => '正在整理最后一句…',
      _Phase.ended => call ? '通话已结束' : '听写已结束',
    };
    final page = Scaffold(
      appBar: AppBar(title: Text(call ? '语音通话' : '语音输入')),
      body: SafeArea(
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 580),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(24, 8, 24, 24),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Expanded(
                    child: Center(
                      child: SingleChildScrollView(
                        child: Column(
                          children: [
                            if (call)
                              const AheAvatar(size: 120)
                            else
                              CircleAvatar(
                                radius: 54,
                                backgroundColor:
                                    theme.colorScheme.primaryContainer,
                                child: Icon(
                                  Icons.mic_none_rounded,
                                  size: 56,
                                  color: theme.colorScheme.onPrimaryContainer,
                                ),
                              ),
                            const SizedBox(height: 24),
                            Text(
                              status,
                              style: theme.textTheme.titleLarge,
                              textAlign: TextAlign.center,
                            ),
                            const SizedBox(height: 20),
                            if (error != null)
                              Text(
                                error!,
                                style: TextStyle(
                                  color: theme.colorScheme.error,
                                ),
                              )
                            else if (phase == _Phase.idle)
                              Text(
                                call
                                    ? '接通后就能聊，随时可以插话。\n\n语音会交给识别服务，转成文字和 AI 聊天。拾光只保存文字，不保存录音。'
                                    : '语音会交给识别服务转成文字，您看过再发。拾光不保存录音。',
                                textAlign: TextAlign.center,
                                style: theme.textTheme.bodyLarge,
                              )
                            else ...[
                              if (partial.isNotEmpty || transcript.isNotEmpty)
                                Text(
                                  partial.isEmpty ? transcript : partial,
                                  style: theme.textTheme.bodyLarge,
                                ),
                              if (question.isNotEmpty)
                                Padding(
                                  padding: const EdgeInsets.only(top: 20),
                                  child: Text(
                                    question,
                                    style: theme.textTheme.bodyLarge!.copyWith(
                                      color: theme.colorScheme.primary,
                                    ),
                                  ),
                                ),
                            ],
                          ],
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(height: 20),
                  if (phase == _Phase.idle)
                    FilledButton.icon(
                      onPressed: _start,
                      icon: Icon(call ? Icons.call : Icons.mic),
                      label: Text(call ? '接通' : '开始听写'),
                    )
                  else if (phase == _Phase.ended)
                    FilledButton(
                      onPressed: () => Navigator.pop(
                        context,
                        call || transcript.isEmpty ? null : transcript,
                      ),
                      child: Text(
                        !call && transcript.isNotEmpty ? '保留已听写的文字' : '返回聊天',
                      ),
                    )
                  else
                    FilledButton.icon(
                      onPressed: active ? _finish : null,
                      style: call
                          ? FilledButton.styleFrom(
                              backgroundColor: theme.colorScheme.error,
                            )
                          : null,
                      icon: Icon(call ? Icons.call_end : Icons.done),
                      label: Text(call ? '结束通话' : '说完了'),
                    ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
    // 通话返回时也要提交最后一句，等服务端保存完再离页。听写仍可直接放弃。
    return PopScope<String>(
      canPop: !call || (!active && phase != _Phase.finishing),
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) _finish();
      },
      child: page,
    );
  }
}
