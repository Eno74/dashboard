/** Deepest camera scale of `.app-space` in styles/shared.css (a page dived into from a widget). */
export const SKY_DEPTH = 1.487;
/** Backing store budget: 64 MB of RGBA, inside every GPU's texture limits. */
const MAX_PIXELS = 4096 * 4096;
const MAX_SIDE = 8192;
/** The nebula is low-frequency; it is drawn at this fraction of the backing size and filtered up. */
const NEBULA_DIVISOR = 4;
const STRIP_PIXELS = 1 << 20;

export interface SkySize {
  width: number;
  height: number;
  /** Backing pixels per CSS pixel. */
  scale: number;
}

/**
 * Backing size for a sky covering `cssWidth`×`cssHeight`: one device pixel per backing pixel at the deepest
 * camera zoom, unless that exceeds the pixel budget or `limit` (the GPU's largest texture side).
 */
export function skySize(cssWidth: number, cssHeight: number, dpr: number, limit: number): SkySize {
  const side = Math.min(MAX_SIDE, limit);
  const scale = Math.min(
    dpr * SKY_DEPTH,
    side / cssWidth,
    side / cssHeight,
    Math.sqrt(MAX_PIXELS / (cssWidth * cssHeight)),
  );
  return {
    width: Math.max(1, Math.min(side, Math.round(cssWidth * scale))),
    height: Math.max(1, Math.min(side, Math.round(cssHeight * scale))),
    scale,
  };
}

/**
 * Whether a sky drawn at `drawn` must be drawn again for the current viewport. The canvas covers the viewport
 * (`object-fit: cover`), so small size changes (a mobile toolbar, a few pixels of window) keep the bitmap;
 * it is redrawn once it would be noticeably soft, or when it holds about twice the pixels it needs.
 */
export function needsRedraw(
  drawn: { width: number; height: number },
  target: SkySize,
  cssWidth: number,
  cssHeight: number,
): boolean {
  const cssPerPixel = Math.max(cssWidth / drawn.width, cssHeight / drawn.height);
  const ratio = cssPerPixel * target.scale;
  return ratio > 1.1 || ratio < 0.7;
}

const VERTEX = `
attribute vec2 corner;
void main() { gl_Position = vec4(corner, 0.0, 1.0); }
`;

const COMMON = `
precision highp float;
uniform vec2 skyPixels;
uniform vec2 passPixels;

float hash(vec2 p) {
  vec3 p3 = fract(vec3(p.xyx) * 0.1031);
  p3 += dot(p3, p3.yzx + 33.33);
  return fract((p3.x + p3.y) * p3.z);
}

float noise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = fract(p);
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash(i), hash(i + vec2(1.0, 0.0)), u.x), mix(hash(i + vec2(0.0, 1.0)), hash(i + vec2(1.0, 1.0)), u.x), u.y);
}

float fbm(vec2 p) {
  float value = 0.0;
  float amplitude = 0.5;
  for (int i = 0; i < 5; i++) {
    value += amplitude * noise(p);
    p = mat2(1.6, 1.2, -1.2, 1.6) * p + 17.1;
    amplitude *= 0.5;
  }
  return value;
}

// Sky coordinates: centred, y down, scaled like a 3:2 picture covering the screen.
float skyScale() { return max(skyPixels.x, 1.5 * skyPixels.y); }
vec2 skyPoint() {
  vec2 px = gl_FragCoord.xy / passPixels * skyPixels;
  return vec2(px.x - 0.5 * skyPixels.x, 0.5 * skyPixels.y - px.y) / skyScale();
}
`;

// Background, a dusty star band falling to the lower right with a warm core, faint nebula and a low glow.
// Alpha carries the star density for the star pass.
const NEBULA = `${COMMON}
void main() {
  vec2 p = skyPoint();
  vec2 dir = vec2(0.84, 0.543);
  vec2 q = p - vec2(0.05, -0.04);
  float along = dot(q, dir);
  float across = dot(q, vec2(-dir.y, dir.x)) + (fbm(p * 2.2 + 3.0) - 0.5) * 0.08;
  float width = mix(0.12, 0.08, smoothstep(-0.45, 0.45, along));
  float core = exp(-across * across / (width * width));
  float halo = exp(-across * across / (width * width * 6.0));
  float rise = smoothstep(-0.6, 0.3, along);
  float clumps = fbm(p * 8.0 + 11.0);
  float dust = smoothstep(0.4, 0.68, fbm(p * 10.0 + vec2(5.0, 9.0)));
  float lane = exp(-pow((across + 0.01) / (width * 0.55), 2.0)) * smoothstep(-0.3, 0.1, along);
  float band = (core * (0.2 + 1.5 * clumps * clumps) + halo * 0.12) * (0.5 + 0.5 * rise) * (1.0 - 0.9 * dust * lane);
  float warmth = smoothstep(-0.05, 0.35, along) * core;

  vec3 color = vec3(0.012, 0.02, 0.043);
  color += vec3(0.006, 0.01, 0.026) * smoothstep(0.5, -0.3, p.y + 0.3 * p.x);
  color += mix(vec3(0.22, 0.27, 0.45), vec3(0.42, 0.35, 0.32), warmth) * band * 0.8;
  float nebula = smoothstep(0.62, 0.85, fbm(p * 9.0 + 23.0)) * core * smoothstep(0.1, 0.3, along);
  color += vec3(0.07, 0.025, 0.08) * nebula;
  color += vec3(0.06, 0.035, 0.016) * exp(-pow((p.y - 0.3) / 0.13, 2.0)) * exp(-pow((p.x - 0.03) / 0.3, 2.0));
  color *= 1.0 - 0.45 * smoothstep(0.25, 0.7, length(p * vec2(1.0, 1.4)));
  gl_FragColor = vec4(color, clamp(0.3 + 2.0 * band, 0.0, 1.0));
}
`;

// Star grid layers: at most one star per cell, anywhere in it. A star's light reaches at most half a cell
// (the fade below), so the four cells around the nearest cell corner hold every star that can touch a pixel.
const STARS = `${COMMON}
uniform sampler2D nebula;

vec3 stars(vec2 p, float cells, float chance, float size, float gain, float halo, float seed, float density) {
  float cellPx = skyScale() / cells;
  float sigma = max(size * skyScale(), 0.75);
  float flux = size * skyScale() / sigma;
  float fade = smoothstep(6.0, 10.0, cellPx / sigma);
  vec2 g = p * cells;
  vec2 corner = floor(g - 0.5);
  vec3 light = vec3(0.0);
  for (int j = 0; j < 2; j++) {
    for (int i = 0; i < 2; i++) {
      vec2 id = corner + vec2(float(i), float(j));
      if (hash(id + seed) > chance * density) continue;
      vec2 d = (g - id - vec2(hash(id + seed + 17.3), hash(id + seed + 41.9))) * cellPx;
      float r2 = dot(d, d) / (2.0 * sigma * sigma);
      float magnitude = gain * (0.2 + 0.8 * pow(hash(id + seed + 7.7), 2.5));
      float tint = hash(id + seed + 3.1);
      vec3 hue = tint < 0.55 ? vec3(0.78, 0.86, 1.0) : tint < 0.88 ? vec3(1.0, 0.98, 0.95) : tint < 0.95 ? vec3(0.65, 0.75, 1.0) : vec3(1.0, 0.82, 0.62);
      light += hue * (exp(-r2) + halo * exp(-r2 / 12.0)) * magnitude;
    }
  }
  return light * flux * flux * fade;
}

void main() {
  vec4 sky = texture2D(nebula, gl_FragCoord.xy / passPixels);
  vec2 p = skyPoint();
  float density = sky.a;
  vec3 color = sky.rgb;
  color += stars(p, 400.0, 0.9, 0.0002, 0.6, 0.0, 1.0, density * density);
  color += stars(p, 330.0, 0.45, 0.00028, 0.55, 0.0, 2.0, 0.35 + 0.65 * density);
  color += stars(p, 170.0, 0.5, 0.00036, 0.85, 0.0, 3.0, 0.45 + 0.55 * density);
  color += stars(p, 80.0, 0.45, 0.00048, 1.2, 0.0, 4.0, 0.6 + 0.4 * density);
  color += stars(p, 30.0, 0.4, 0.00065, 1.8, 0.05, 5.0, 1.0);
  color += (hash(gl_FragCoord.xy + 91.0) - 0.5) / 255.0;
  gl_FragColor = vec4(color, 1.0);
}
`;

function program(gl: WebGLRenderingContext, fragment: string): WebGLProgram | null {
  const linked = gl.createProgram();
  for (const [type, source] of [
    [gl.VERTEX_SHADER, VERTEX],
    [gl.FRAGMENT_SHADER, fragment],
  ] as const) {
    const shader = gl.createShader(type);
    if (!shader) return null;
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(linked, shader);
  }
  gl.bindAttribLocation(linked, 0, 'corner');
  gl.linkProgram(linked);
  return gl.getProgramParameter(linked, gl.LINK_STATUS) ? linked : null;
}

/**
 * Draws one pass in horizontal strips of about STRIP_PIXELS each, flushed one task apart, so a slow
 * (software) GPU still finds time between them for the page's own frames.
 */
async function drawPass(
  gl: WebGLRenderingContext,
  linked: WebGLProgram,
  sky: SkySize,
  width: number,
  height: number,
): Promise<void> {
  // biome-ignore lint/correctness/useHookAtTopLevel: WebGLRenderingContext.useProgram, not a React hook
  gl.useProgram(linked);
  gl.viewport(0, 0, width, height);
  gl.uniform2f(gl.getUniformLocation(linked, 'skyPixels'), sky.width, sky.height);
  gl.uniform2f(gl.getUniformLocation(linked, 'passPixels'), width, height);
  const rows = Math.max(1, Math.floor(STRIP_PIXELS / width));
  gl.enable(gl.SCISSOR_TEST);
  for (let y = 0; y < height; y += rows) {
    gl.scissor(0, y, width, Math.min(rows, height - y));
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    gl.flush();
    const next = Promise.withResolvers<void>();
    setTimeout(next.resolve);
    await next.promise;
  }
  gl.disable(gl.SCISSOR_TEST);
}

export interface SkyRequest {
  width: number;
  height: number;
  dpr: number;
}

export interface SkyDrawn {
  bitmap: ImageBitmap;
  size: SkySize;
  /** The GPU's largest usable texture side, for sizing later redraws. */
  limit: number;
}

/**
 * Draws the sky on the GPU (in the sky worker); null where WebGL is unavailable, and the page keeps its flat
 * base colour. The result is copied out of the context, which is then released: a bitmap transferred from a
 * WebGL canvas dies with its context, and keeping the context alive would hold a second full-size buffer.
 */
export async function drawSky({ width: cssWidth, height: cssHeight, dpr }: SkyRequest): Promise<SkyDrawn | null> {
  if (typeof OffscreenCanvas === 'undefined') return null;
  const canvas = new OffscreenCanvas(1, 1);
  // The buffer must survive the tasks between strips.
  const gl = canvas.getContext('webgl', {
    alpha: false,
    antialias: false,
    depth: false,
    stencil: false,
    preserveDrawingBuffer: true,
  });
  if (!gl) return null;
  try {
    const viewport = gl.getParameter(gl.MAX_VIEWPORT_DIMS) as Int32Array;
    const limit = Math.min(
      gl.getParameter(gl.MAX_TEXTURE_SIZE),
      gl.getParameter(gl.MAX_RENDERBUFFER_SIZE),
      ...viewport,
    );
    const target = skySize(cssWidth, cssHeight, dpr, limit);
    canvas.width = target.width;
    canvas.height = target.height;
    // The drawing buffer can come out smaller than asked when memory is short.
    const size = {
      width: gl.drawingBufferWidth,
      height: gl.drawingBufferHeight,
      scale: (target.scale * gl.drawingBufferWidth) / target.width,
    };
    const nebulaProgram = program(gl, NEBULA);
    const starProgram = program(gl, STARS);
    if (!nebulaProgram || !starProgram) return null;

    gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);

    const nebulaWidth = Math.ceil(size.width / NEBULA_DIVISOR);
    const nebulaHeight = Math.ceil(size.height / NEBULA_DIVISOR);
    gl.bindTexture(gl.TEXTURE_2D, gl.createTexture());
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, nebulaWidth, nebulaHeight, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.bindFramebuffer(gl.FRAMEBUFFER, gl.createFramebuffer());
    gl.framebufferTexture2D(
      gl.FRAMEBUFFER,
      gl.COLOR_ATTACHMENT0,
      gl.TEXTURE_2D,
      gl.getParameter(gl.TEXTURE_BINDING_2D),
      0,
    );
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) return null;
    await drawPass(gl, nebulaProgram, size, nebulaWidth, nebulaHeight);

    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    await drawPass(gl, starProgram, size, size.width, size.height);
    return { bitmap: await createImageBitmap(canvas), size, limit };
  } finally {
    gl.getExtension('WEBGL_lose_context')?.loseContext();
  }
}
