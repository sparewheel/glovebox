class Glovebox < Formula
  desc "Key-value store and cache in a single binary"
  homepage "https://github.com/sparewheel/glovebox"
  url "https://github.com/sparewheel/glovebox/archive/refs/tags/v0.0.5.tar.gz"
  sha256 "c8516b5336386a0767a4e7ad31bcf822ac0cee9699e3191ea3d1af1890c4b976"
  license "MIT"
  head "https://github.com/sparewheel/glovebox.git", branch: "main"

  depends_on "go" => :build

  def install
    system "go", "build", *std_go_args(ldflags: "-s -w -X main.version=#{version}"), "./cmd/glovebox"
  end

  service do
    run [opt_bin/"glovebox", "server", "-dir", var/"glovebox"]
    keep_alive crashed: true
    log_path var/"log/glovebox.log"
    error_log_path var/"log/glovebox.log"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/glovebox version")
  end
end
