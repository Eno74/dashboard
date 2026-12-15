/** Longest side of a custom link icon in pixels; larger images are scaled down to it. */
export const LINK_ICON_SIZE = 96;

/** Largest image file read at all; the saved icon itself is a small PNG. */
const MAX_INPUT_BYTES = 10 << 20;

/** Raster formats a browser can decode. SVG is left out on purpose (the server refuses it too). */
const ICON_TYPES: Record<string, true> = {
  'image/png': true,
  'image/jpeg': true,
  'image/webp': true,
  'image/gif': true,
  'image/x-icon': true,
  'image/vnd.microsoft.icon': true,
  'image/bmp': true,
};

/** The first image among dropped, pasted or chosen files. */
export function firstImage(files: FileList | readonly File[] | null | undefined): File | undefined {
  return Array.from(files ?? []).find((file) => file.type.startsWith('image/'));
}

/** Why the file cannot become an icon, or null when it may. */
export function iconFileProblem(file: Pick<File, 'type' | 'size'>): string | null {
  if (ICON_TYPES[file.type] !== true) return 'PNG, JPEG, WebP, GIF, ICO, BMP 이미지만 쓸 수 있습니다.';
  if (file.size > MAX_INPUT_BYTES) return '이미지가 너무 큽니다(10MB까지).';
  return null;
}

/**
 * Square canvas side and where the image goes on it: the whole image, centered,
 * scaled down to at most max pixels and never scaled up.
 */
export function fitIcon(width: number, height: number, max: number) {
  const scale = Math.min(1, max / Math.max(width, height));
  const w = Math.max(1, Math.round(width * scale));
  const h = Math.max(1, Math.round(height * scale));
  const size = Math.max(w, h);
  return { size, x: Math.floor((size - w) / 2), y: Math.floor((size - h) / 2), w, h };
}

/** Decodes an image file and redraws it as a small square PNG data: URL. */
export async function iconFromFile(file: File): Promise<string> {
  const problem = iconFileProblem(file);
  if (problem !== null) throw new Error(problem);
  const source = URL.createObjectURL(file);
  try {
    const image = new Image();
    image.src = source;
    try {
      await image.decode();
    } catch {
      throw new Error('이미지를 읽지 못했습니다.');
    }
    const fit = fitIcon(image.naturalWidth, image.naturalHeight, LINK_ICON_SIZE);
    const canvas = document.createElement('canvas');
    canvas.width = fit.size;
    canvas.height = fit.size;
    const context = canvas.getContext('2d');
    if (context === null) throw new Error('이미지를 줄이지 못했습니다.');
    context.imageSmoothingQuality = 'high';
    context.drawImage(image, fit.x, fit.y, fit.w, fit.h);
    return canvas.toDataURL('image/png');
  } finally {
    URL.revokeObjectURL(source);
  }
}
