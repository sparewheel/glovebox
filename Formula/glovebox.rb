class Glovebox < Formula
  desc "Key-value store and cache in a single binary"
  homepage "https://github.com/sparewheel/glovebox"
  url "https://github.com/sparewheel/glovebox/archive/refs/tags/v0.0.1.tar.gz"
  sha256 "38ed5803e701530517c0255ceb6a011cdd15a4a9d35ba287595eef5a74ea29f7"
  license "MIT"
  head "https://github.com/sparewheel/glovebox.git", branch: "main"

  depends_on "go" => :build

  def install
    system "go", "build", *std_go_args(ldflags: "-s -w -X main.version=#{version}"), "./cmd/glovebox"
  end

  service do
    run [opt_bin/"glovebox", "server"]
    keep_alive crashed: true
    log_path var/"log/glovebox.log"
    error_log_path var/"log/glovebox.log"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/glovebox version")
  end
end
