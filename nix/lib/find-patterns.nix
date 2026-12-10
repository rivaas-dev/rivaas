# Common find patterns for Go module discovery
{
  # All modules except examples. tools/forge is outside the workspace.
  nonExamples = "-name 'go.mod' -type f ! -path '*/tools/*' ! -path '*/examples/*' ! -path '*/example/*' -exec dirname {} \\;";

  # Only examples
  examplesOnly = "\\( -path '*/examples/*' -o -path '*/example/*' \\) -name 'go.mod' -exec dirname {} \\;";

  # All modules including examples. tools/forge is outside the workspace.
  allModules = "-name 'go.mod' -type f ! -path '*/tools/*' -exec dirname {} \\;";

  # Root-level and middleware modules (excludes examples/benchmarks/integration test module).
  # tools/forge is not a released module.
  rootModules = "-name 'go.mod' -type f ! -path '*/tools/*' ! -path '*/examples/*' ! -path '*/example/*' ! -path '*/benchmarks/*' ! -path '*/integration/*' -exec dirname {} \\;";
}
