#!/usr/bin/env python3
"""Gera gráficos comparativos a partir do JSON bruto em results/raw/latest.json."""

import json
import sys
from pathlib import Path

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
import numpy as np
import pandas as pd

TOPOLOGIES = ["go", "cgo", "grpc", "rust"]
LABELS = {
    "go": "Go Puro",
    "cgo": "Go + Rust (CGO)",
    "grpc": "Go + Rust (gRPC)",
    "rust": "Rust Puro (Axum)",
}
COLORS = {
    "go": "#00ADD8",
    "cgo": "#F59E0B",
    "grpc": "#8B5CF6",
    "rust": "#E44D26",
}
WORKLOAD_TITLES = {
    "crypto": "Crypto (PBKDF2 10k iters)",
    "dlp": "DLP (50 logs RE2 + SHA-256)",
    "concurrency": "Concurrency (500 tasks / 2ms I/O)",
}

plt.rcParams.update({
    "figure.facecolor": "#FFFFFF",
    "axes.facecolor": "#F8FAFC",
    "axes.edgecolor": "#CBD5E1",
    "axes.grid": True,
    "grid.color": "#E2E8F0",
    "grid.linestyle": "--",
    "grid.alpha": 0.8,
    "font.size": 10,
    "axes.titlesize": 12,
    "axes.titleweight": "bold",
})


def load_data(json_path: Path) -> tuple[pd.DataFrame, pd.DataFrame, dict]:
    with json_path.open("r", encoding="utf-8") as f:
        raw = json.load(f)

    def flatten(items: list[dict]) -> pd.DataFrame:
        rows = []
        for item in items:
            rows.append({
                "workload": item["workload"],
                "topology": item["topology"],
                "param_value": item.get("param_value", 0),
                "rps": item["rps"],
                "error_rate_pct": item["error_rate_pct"],
                "lat_mean": item["latency_ms"]["mean"],
                "lat_p50": item["latency_ms"]["p50"],
                "lat_p95": item["latency_ms"]["p95"],
                "lat_p99": item["latency_ms"]["p99"],
                "comp_mean": item["compute_ms"]["mean"],
                "overhead_mean": item["overhead_mean_ms"],
                "peak_cpu": item["resources"]["peak_cpu_pct"],
                "avg_cpu": item["resources"]["avg_cpu_pct"],
                "peak_mem": item["resources"]["peak_mem_mib"],
                "avg_mem": item["resources"]["avg_mem_mib"],
            })
        return pd.DataFrame(rows)

    return flatten(raw.get("main_suite", [])), flatten(raw.get("crypto_curve", [])), raw.get("config", {})


def plot_throughput(df: pd.DataFrame, out_dir: Path) -> None:
    workloads = ["crypto", "dlp", "concurrency"]
    fig, axes = plt.subplots(1, 3, figsize=(16, 5.2))
    fig.suptitle("Throughput Comparativo (RPS — Maior é Melhor)", fontsize=14, fontweight="bold", y=0.98)

    for ax, wl in zip(axes, workloads):
        sub = df[df["workload"] == wl].set_index("topology").reindex(TOPOLOGIES)
        values = sub["rps"].fillna(0).values
        bars = ax.bar(
            [LABELS[t] for t in TOPOLOGIES],
            values,
            color=[COLORS[t] for t in TOPOLOGIES],
            edgecolor="#1E293B",
            linewidth=0.6,
            width=0.62,
        )
        ax.set_title(WORKLOAD_TITLES[wl])
        ax.set_ylabel("Requests / sec (RPS)")
        ax.tick_params(axis="x", rotation=18)
        ax.set_axisbelow(True)

        ymax = max(values) if len(values) > 0 and max(values) > 0 else 1.0
        ax.set_ylim(0, ymax * 1.18)
        for bar, val in zip(bars, values):
            ax.text(
                bar.get_x() + bar.get_width() / 2.0,
                val + ymax * 0.02,
                f"{val:,.0f}",
                ha="center",
                va="bottom",
                fontsize=9,
                fontweight="bold",
            )

    fig.tight_layout(rect=[0, 0, 1, 0.94])
    fig.savefig(out_dir / "throughput_rps.png", dpi=160)
    plt.close(fig)


def plot_latency_percentiles(df: pd.DataFrame, out_dir: Path) -> None:
    workloads = ["crypto", "dlp", "concurrency"]
    fig, axes = plt.subplots(1, 3, figsize=(16.5, 5.5))
    fig.suptitle("Latência Ponta a Ponta — Percentis P50 / P95 / P99 (ms — Menor é Melhor)", fontsize=14, fontweight="bold", y=0.98)

    x = np.arange(len(TOPOLOGIES))
    width = 0.25

    for ax, wl in zip(axes, workloads):
        sub = df[df["workload"] == wl].set_index("topology").reindex(TOPOLOGIES)
        p50 = sub["lat_p50"].fillna(0).values
        p95 = sub["lat_p95"].fillna(0).values
        p99 = sub["lat_p99"].fillna(0).values

        ax.bar(x - width, p50, width, label="P50", color="#0EA5E9", edgecolor="#0F172A", linewidth=0.5)
        ax.bar(x, p95, width, label="P95", color="#F59E0B", edgecolor="#0F172A", linewidth=0.5)
        ax.bar(x + width, p99, width, label="P99", color="#EF4444", edgecolor="#0F172A", linewidth=0.5)

        ax.set_title(WORKLOAD_TITLES[wl])
        ax.set_ylabel("Latência (ms)")
        ax.set_xticks(x)
        ax.set_xticklabels([LABELS[t] for t in TOPOLOGIES], rotation=18)
        ax.set_axisbelow(True)
        ax.legend(frameon=True, fontsize=8.5)

        ymax = max(np.max(p99), 1.0)
        ax.set_ylim(0, ymax * 1.18)
        for xi, val in zip(x + width, p99):
            ax.text(xi, val + ymax * 0.02, f"{val:.1f}", ha="center", va="bottom", fontsize=8)

    fig.tight_layout(rect=[0, 0, 1, 0.94])
    fig.savefig(out_dir / "latency_percentiles.png", dpi=160)
    plt.close(fig)


def plot_inflection_curve(curve_df: pd.DataFrame, out_dir: Path) -> None:
    if curve_df.empty:
        return

    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(15, 5.5))
    fig.suptitle("Curva de Inflexão /crypto — PBKDF2-HMAC-SHA256 (CGO vs gRPC vs Nativos)", fontsize=14, fontweight="bold", y=0.98)

    for topo in TOPOLOGIES:
        sub = curve_df[curve_df["topology"] == topo].sort_values("param_value")
        if sub.empty:
            continue
        ax1.plot(
            sub["param_value"],
            sub["rps"],
            marker="o",
            linewidth=2.2,
            label=LABELS[topo],
            color=COLORS[topo],
        )
        ax2.plot(
            sub["param_value"],
            sub["lat_p95"],
            marker="s",
            linewidth=2.2,
            label=LABELS[topo],
            color=COLORS[topo],
        )

    ax1.set_xscale("log")
    ax1.set_yscale("log")
    ax1.set_title("Throughput (RPS) vs Iterações PBKDF2")
    ax1.set_xlabel("Iterações PBKDF2 (escala log)")
    ax1.set_ylabel("RPS (escala log — Maior é Melhor)")
    ax1.legend(frameon=True)

    ax2.set_xscale("log")
    ax2.set_yscale("log")
    ax2.set_title("Latência P95 (ms) vs Iterações PBKDF2")
    ax2.set_xlabel("Iterações PBKDF2 (escala log)")
    ax2.set_ylabel("Latência P95 ms (escala log — Menor é Melhor)")
    ax2.legend(frameon=True)

    fig.tight_layout(rect=[0, 0, 1, 0.94])
    fig.savefig(out_dir / "cgo_inflection_curve.png", dpi=160)
    plt.close(fig)


def plot_resources(df: pd.DataFrame, out_dir: Path) -> None:
    workloads = ["crypto", "dlp", "concurrency"]
    x = np.arange(len(workloads))
    width = 0.19

    max_mem = max(float(df["peak_mem"].max()), 1.0)
    max_cpu = max(float(df["peak_cpu"].max()), 1.0)

    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(15.5, 5.6))
    fig.suptitle("Consumo de Recursos nos Containers (gRPC = Gateway Go + Worker Rust)", fontsize=14, fontweight="bold", y=0.98)

    for idx, topo in enumerate(TOPOLOGIES):
        sub = df[df["topology"] == topo].set_index("workload").reindex(workloads)
        offset = (idx - 1.5) * width

        mem_vals = sub["peak_mem"].fillna(0).values
        cpu_vals = sub["peak_cpu"].fillna(0).values

        bars_mem = ax1.bar(x + offset, mem_vals, width, label=LABELS[topo], color=COLORS[topo], edgecolor="#0F172A", linewidth=0.5)
        bars_cpu = ax2.bar(x + offset, cpu_vals, width, label=LABELS[topo], color=COLORS[topo], edgecolor="#0F172A", linewidth=0.5)

        for bar, val in zip(bars_mem, mem_vals):
            ax1.text(bar.get_x() + bar.get_width() / 2, val + max_mem * 0.018, f"{val:.1f}", ha="center", va="bottom", fontsize=7.8)
        for bar, val in zip(bars_cpu, cpu_vals):
            ax2.text(bar.get_x() + bar.get_width() / 2, val + max_cpu * 0.016, f"{val:.0f}%", ha="center", va="bottom", fontsize=7.8)

    ax1.set_title("Pico de Memória RSS (MiB — Limite: 512 MiB/container)")
    ax1.set_xticks(x)
    ax1.set_xticklabels([WORKLOAD_TITLES[w] for w in workloads], rotation=10)
    ax1.set_ylabel("Memória RSS (MiB)")
    ax1.set_ylim(0, max_mem * 1.32)
    ax1.set_axisbelow(True)
    ax1.legend(frameon=True, fontsize=8.5, loc="upper left", ncol=2)

    ax2.set_title("Pico de Uso de CPU (% — Limite: 200% = 2 vCPUs/container)")
    ax2.set_xticks(x)
    ax2.set_xticklabels([WORKLOAD_TITLES[w] for w in workloads], rotation=10)
    ax2.set_ylabel("CPU (%)")
    ax2.set_ylim(0, max_cpu * 1.28)
    ax2.set_axisbelow(True)
    ax2.legend(frameon=True, fontsize=8.5, loc="upper right", ncol=2)

    fig.tight_layout(rect=[0, 0, 1, 0.94])
    fig.savefig(out_dir / "resource_usage.png", dpi=160)
    plt.close(fig)


def main() -> None:
    json_path = Path(sys.argv[1]) if len(sys.argv) > 1 else Path("results/raw/latest.json")
    if not json_path.exists():
        print(f"[ERRO] Arquivo de entrada não encontrado: {json_path}", file=sys.stderr)
        sys.exit(1)

    out_dir = Path("results/charts")
    out_dir.mkdir(parents=True, exist_ok=True)

    main_df, curve_df, _ = load_data(json_path)
    plot_throughput(main_df, out_dir)
    plot_latency_percentiles(main_df, out_dir)
    plot_inflection_curve(curve_df, out_dir)
    plot_resources(main_df, out_dir)

    print("Gráficos gerados com sucesso em results/charts/:")
    for p in sorted(out_dir.glob("*.png")):
        print(f"  - {p}")


if __name__ == "__main__":
    main()
