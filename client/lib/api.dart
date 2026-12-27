import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:http/http.dart' as http;

typedef Json = Map<String, dynamic>;

class RequestError implements Exception {
  const RequestError(this.message);
  final String message;
}

String messageFor(Object error) {
  if (error is RequestError) return error.message;
  if (error is TimeoutException) return '这次等得有点久，请检查连接后再试。';
  return '暂时无法连接，请检查服务地址和网络。';
}

class MemoirApi {
  MemoirApi(String address, this.code, {http.Client? client})
    : base = address.trim().replaceAll(RegExp(r'/+$'), ''),
      _client = client ?? http.Client() {
    final uri = Uri.tryParse(base);
    if (uri == null ||
        uri.host.isEmpty ||
        uri.userInfo.isNotEmpty ||
        uri.hasQuery ||
        uri.hasFragment ||
        (uri.scheme != 'https' && !(kDebugMode && uri.scheme == 'http'))) {
      throw const RequestError('请填写完整的服务地址，例如 https://memoir.example.com');
    }
    if (code.isEmpty) throw const RequestError('请输入试访码。');
  }

  final String base;
  final String code;
  final http.Client _client;

  Map<String, String> get headers => {'Authorization': 'Bearer $code'};
  String url(String path) => '$base/api/books$path';

  Future<Uint8List> _request(String method, String path, Json? data) async {
    final request = http.Request(method, Uri.parse(url(path)));
    request.headers.addAll(headers);
    if (data != null) {
      request.headers['Content-Type'] = 'application/json; charset=utf-8';
      request.bodyBytes = utf8.encode(jsonEncode(data));
    }
    final response = await _client
        .send(request)
        .then(http.Response.fromStream)
        .timeout(const Duration(seconds: 105));
    if (response.statusCode >= 400) {
      if (response.headers['content-type']?.contains('application/json') ==
          true) {
        final error = jsonDecode(utf8.decode(response.bodyBytes)) as Json;
        throw RequestError(error['error'] as String);
      }
      throw const RequestError('服务暂时不可用，请稍后再试。');
    }
    return response.bodyBytes;
  }

  Future<Json> request(String path, {String method = 'GET', Json? data}) async {
    final bytes = await _request(method, path, data);
    if (bytes.isEmpty) return {};
    return jsonDecode(utf8.decode(bytes)) as Json;
  }

  Future<Uint8List> export(int id, String format) =>
      _request('GET', '/$id/export/$format', null);

  Future<WebSocket> voice(int id, {required bool call}) {
    final uri = Uri.parse(url('/$id/voice'));
    final ws = uri.replace(
      scheme: uri.scheme == 'https' ? 'wss' : 'ws',
      queryParameters: {'mode': call ? 'call' : 'note'},
    );
    return WebSocket.connect(ws.toString(), headers: headers);
  }

  void close() => _client.close();
}
