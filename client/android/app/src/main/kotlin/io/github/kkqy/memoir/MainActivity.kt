package io.github.kkqy.memoir

import android.content.Intent
import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioTrack
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicInteger

class MainActivity : FlutterActivity() {
    private lateinit var invitations: MethodChannel

    private fun invitation(intent: Intent): String? {
        val link = intent.data ?: return null
        if (intent.action != Intent.ACTION_VIEW || link.scheme != packageName || link.host != "join") return null
        return link.getQueryParameter("invitation")
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        invitation(intent)?.let { invitations.invokeMethod("open", it) }
    }

    // 播放任务串行执行。插话时立即变更轮次，正在写入和排队中的旧音频都会停止。
    private val output = Executors.newSingleThreadExecutor()
    private val generation = AtomicInteger()
    private var track: AudioTrack? = null
    private var writtenFrames = 0L

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        invitations = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "memoir/invitation")
        invitations.setMethodCallHandler { call, result ->
            if (call.method == "initial") result.success(invitation(intent))
            else result.notImplemented()
        }
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "memoir/playback")
            .setMethodCallHandler { call, result ->
                if (call.method == "flush") generation.incrementAndGet()
                val turn = generation.get()
                output.execute {
                    try {
                        when (call.method) {
                            "play" -> {
                                if (turn == generation.get()) play(call.arguments as ByteArray, turn)
                                result.success(null)
                            }
                            "drain" -> {
                                val player = track
                                // 所有字节写进系统缓冲区后，等扬声器实际播放到最后一帧。
                                while (turn == generation.get() && player != null &&
                                    player.playbackHeadPosition.toLong() < writtenFrames) {
                                    Thread.sleep(10)
                                }
                                val played = turn == generation.get() && writtenFrames > 0
                                releasePlayer()
                                result.success(played)
                            }
                            "flush" -> {
                                releasePlayer()
                                result.success(null)
                            }
                            else -> result.notImplemented()
                        }
                    } catch (error: Exception) {
                        releasePlayer()
                        result.error("playback", "无法播放这段语音", null)
                    }
                }
            }
    }

    private fun play(bytes: ByteArray, turn: Int) {
        val player = track ?: run {
            val rate = 24000
            val channel = AudioFormat.CHANNEL_OUT_MONO
            val pcm = AudioFormat.ENCODING_PCM_16BIT
            AudioTrack.Builder()
                .setAudioAttributes(AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build())
                .setAudioFormat(AudioFormat.Builder()
                    .setSampleRate(rate).setChannelMask(channel).setEncoding(pcm).build())
                .setBufferSizeInBytes(maxOf(AudioTrack.getMinBufferSize(rate, channel, pcm), 4800))
                .setTransferMode(AudioTrack.MODE_STREAM)
                .build().also {
                    track = it
                    it.play()
                }
        }
        var offset = 0
        while (offset < bytes.size && turn == generation.get()) {
            val n = player.write(bytes, offset, bytes.size - offset, AudioTrack.WRITE_NON_BLOCKING)
            check(n >= 0)
            if (n == 0) Thread.sleep(8)
            offset += n
            writtenFrames += n / 2
        }
    }

    private fun releasePlayer() {
        track?.run {
            if (playState == AudioTrack.PLAYSTATE_PLAYING) pause()
            flush()
            release()
        }
        track = null
        writtenFrames = 0L
    }

    override fun onDestroy() {
        generation.incrementAndGet()
        output.execute { releasePlayer() }
        output.shutdown()
        super.onDestroy()
    }
}
