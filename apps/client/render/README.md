# Android 视频渲染

## 来源和重建

- 框架依赖保持 MyGo beta.8 的官方 videoplayer。`MoonMediaTracks` 只绑定唯一可见且已就绪的 PlayerView，排除 2 dp 预准备视图。MediaPlayer 继续管理解码、时钟、音轨、拖动和进度。
- [Anime4K 上游 GLSL](https://github.com/bloc97/Anime4K/tree/7684e9586f8dcc738af08a1cdceb024cc184f426/glsl/Upscale) 使用 MIT 许可。将该提交的 `Anime4K_Upscale_CNN_x2_S.glsl` 和 `Anime4K_Upscale_CNN_x2_M.glsl` 原始字节分别保存为 `S.glsl` 和 `M.glsl`，在 `apps/client` 执行 `python render/generate_cnn.py <原文件目录>`。脚本先核对两份 SHA-256，再将 mpv 采样和像素重排转换为 GLES 3.0，保留卷积权重、偏置和许可。构建直接使用生成的 `MoonCnnShaders.kt`，无需下载模型。
- [ass-kt 0.5.1](https://github.com/peerless2012/libass-android/tree/v0.5.1) 使用 MIT 许可，底层 [libass](https://github.com/libass/libass/blob/master/COPYING) 使用 ISC 许可。Gradle 坐标 `io.github.peerless2012:ass-kt:0.5.1`，[Maven Central AAR 摘要](https://repo.maven.apache.org/maven2/io/github/peerless2012/ass-kt/0.5.1/ass-kt-0.5.1.aar.sha256) 为 `1051212faf98ef956e06992b002d43cfdc81b6c60dcd32662e8d3ff52d584d65`。AAR 自带 JNI 类保留规则。更新时复核 `AssTrack`、`AssRender`、`AssFrame`、`AssTex` 及 JNI 位图与空帧语义。应用内可从播放工具查看 [许可](NOTICES.txt)。

## 渲染和回退

默认使用原画。选择 S 或 M 时，先在独立 EGL 上下文检查外部纹理、FP16 帧缓冲和所有着色器，再将同一解码器输出接到 SurfaceTexture。视频按源尺寸采样，S 用四层卷积，M 用七层卷积和一次多层特征组合。两者均生成四个亮度残差并重排到双倍宽高，再绘入原 TextureView。原有线条增强独立开关，不计作超分。

S 限 1280×720 像素总量，M 限 960×540，最长边均限 1920。尺寸变更、渲染失败、连续八次绘制各超过 80 ms 或播放期间四秒无新帧会尝试恢复直接输出。关闭时先断开解码器，释放 EGL 窗口再恢复，切换模式等待旧管线结束。页面关闭或视图脱离后，命令和回调按播放实例及序号隔离。

本地 UTF-8 ASS/SSA 上限 2 MiB。原始脚本交给 libass，包含矢量和覆盖标签。使用系统可用的 Roboto 和 Noto Sans CJK，字体与网页资源可能不同。工作线程按播放器毫秒时钟减去字幕延迟取样，按视频实际矩形绘制预乘透明位图，最长边 1920。无变化时复用，空帧清除。关闭时移除叠层并在工作线程依次释放渲染器、字幕轨和库。初始化失败保留可解析的文字，纯矢量无文字回退。

## 离线像素检查

在 `apps/client` 使用 Python 3.10+、NumPy、Pillow、支持 ass 滤镜的 FFmpeg 和 GLES 3.0。Windows 指向含 `libEGL.dll` 和 `libGLESv2.dll` 的本机 ANGLE 目录。Linux 使用系统 EGL/GLES 库，省略 `--egl`。无需浏览器或账号。

```powershell
python render/verify.py --egl <ANGLE目录> --out <输出目录>
```

脚本生成 384×216 线条和几何图，降至 192×108 后执行与客户端相同的顶点和 CNN 着色器，对照双线性放大。检查不同像素数、两模型差异及相对原图 PSNR，保留 PNG。另用 FFmpeg/libass 对 [合成字幕](fixture.ass) 按固定时间取样，比较矢量中心、旋转跨度、淡入、分段高亮、消失及重复取样。此项是参考渲染，未执行 Android JNI。硬件解码、外部纹理、音画同步、暂停恢复、全屏与画中画切换、字幕字体和持续负载仍需 Android 设备验证。

## 网页六档和设备预算

从仓库锁定的 anime4k-webgpu 1.0.0 提取七组卷积的原始矩阵和偏置。执行 `python render/generate_web.py <anime4k-webgpu 包目录>` 可核验包内 index.js 摘要并生成 MoonWeights.kt。使用五种 GLES 内核按层装载参数，边缘采样限制在图内。全档先做横纵亮度上限和高光限制。A 与 B 分别先用 CNNVL 和 CNNSoftVL 修复，再用 CNNx2VL 放大。C 走 DenoiseCNNx2VL。AA 在缩小前加 CNNM，BB 和 CA 在缩小后分别加 CNNSoftM 和 CNNM。1.5× 缩到目标尺寸，3× 缩到向上取整的半幅。3× 和 4× 最后追加 CNNx2M。

原生管线复用空闲同尺寸纹理，分配前按可用内存、内存等级、最大边长和采样器数量筛选。360p 2× 估算基础三档约 51 MiB，增强档约 108 MiB。低内存设备上限 48 MiB，其他设备上限 160 MiB。2.5 秒窗口内渲染占用超过 90% 或连续八帧超过 80 ms 触发降级。轻量 S 和 M 固定为 2×。

在 apps/client 用 kotlinc 编译 MoonAnime.kt、MoonWeights.kt、MoonCnnShaders.kt 和 render/CheckAnime.kt，执行入口 dev.mygo.CheckAnimeKt 并传入输出目录。接着运行 `python -B render/verify_modes.py --graphs <输出目录> --out <图片目录> --egl <ANGLE目录>`，检查实际阶段顺序、倍率、奇数宽高和像素差异。Linux 省略 --egl。
