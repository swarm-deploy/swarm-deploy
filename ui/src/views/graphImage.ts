import { enumLabel, t } from "../i18n";
import { triggerBlobDownload } from "../utils/download";
import type { Box } from "./serviceGraph";

// Export the entire scene at its layout coordinates, independent of the viewport.
export async function downloadGraph(nodes: Box[], edges: { path: string }[], width: number, height: number) {
  const styles = getComputedStyle(document.documentElement);
  const color = (token: string) => styles.getPropertyValue(token).trim();
  const addresses = nodes.flatMap(node => node.endpoints.map(endpoint => node.name + "   " + endpoint));
  const columns = Math.max(24, Math.floor((width - 48) / 8));
  const lines = addresses.flatMap(address => address.match(new RegExp(`.{1,${columns}}`, "gu")) ?? []);
  const totalHeight = height + (lines.length ? 60 + lines.length * 20 : 0);
  // Limit both the longest side and the memory allocated for large maps.
  const scale = Math.min(2, 16384 / Math.max(width, totalHeight), Math.sqrt(16_000_000 / (width * totalHeight)));
  const canvas = document.createElement("canvas");
  canvas.width = Math.ceil(width * scale);
  canvas.height = Math.ceil(totalHeight * scale);
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error(t("graph.canvasUnavailable"));
  ctx.scale(scale, scale);
  ctx.fillStyle = color("--graph-stage");
  ctx.fillRect(0, 0, width, totalHeight);
  ctx.strokeStyle = ctx.fillStyle = color("--graph-edge");
  ctx.lineWidth = 2;
  for (const { path } of edges) {
    ctx.stroke(new Path2D(path));
    const curve = document.createElementNS("http://www.w3.org/2000/svg", "path");
    curve.setAttribute("d", path);
    const length = curve.getTotalLength();
    const tip = curve.getPointAtLength(length);
    const base = curve.getPointAtLength(Math.max(0, length - 10));
    ctx.save();
    ctx.translate(tip.x, tip.y);
    ctx.rotate(Math.atan2(tip.y - base.y, tip.x - base.x));
    ctx.fill(new Path2D("M0 0 L-10 5 L-10 -5Z"));
    ctx.restore();
  }
  for (const node of nodes) {
    ctx.fillStyle = color("--graph-node");
    ctx.strokeStyle = color("--border-strong");
    ctx.beginPath();
    ctx.roundRect(node.x, node.y, node.width, node.height, 8);
    ctx.fill();
    ctx.stroke();
    ctx.fillStyle = color("--text");
    ctx.font = "600 14px monospace";
    node.lines.forEach((line, i) => ctx.fillText(line, node.x + 12, node.y + 25 + i * 18, node.width - 24));
    ctx.font = "12px sans-serif";
    ctx.fillStyle = color("--muted");
    ctx.fillText(enumLabel("serviceTypes", node.kind), node.x + 12, node.y + node.height - 14, node.width - 24);
  }
  if (lines.length) {
    ctx.fillStyle = color("--text");
    ctx.font = "bold 14px sans-serif";
    ctx.fillText(t("graph.addresses"), 24, height + 16);
    ctx.font = "13px monospace";
    lines.forEach((line, i) => ctx.fillText(line, 24, height + 42 + i * 20, width - 48));
  }
  triggerBlobDownload(await canvasToBlob(canvas), buildDownloadFileName());
}

function canvasToBlob(canvas: HTMLCanvasElement): Promise<Blob> {
  return new Promise((resolve, reject) => {
    canvas.toBlob((blob) => {
      if (!blob) {
        reject(new Error(t("graph.pngFailed")));
        return;
      }

      resolve(blob);
    }, "image/png");
  });
}

function buildDownloadFileName(): string {
  const now = new Date();
  const year = now.getFullYear();
  const month = String(now.getMonth() + 1).padStart(2, "0");
  const day = String(now.getDate()).padStart(2, "0");
  const hours = String(now.getHours()).padStart(2, "0");
  const minutes = String(now.getMinutes()).padStart(2, "0");

  return `dependency-graph-${year}-${month}-${day}-${hours}${minutes}.png`;
}
